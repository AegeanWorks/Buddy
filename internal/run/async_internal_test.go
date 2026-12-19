package run

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
)

type asyncHarness struct {
	root  string
	world string
	cfg   config.Config
	st    *store.Store
	sess  *session.Session
	clk   *clock.Fake
	r     *Runner
}

func newAsyncHarness(t *testing.T) *asyncHarness {
	t.Helper()
	root := t.TempDir()
	world := filepath.Join(root, "world")
	for _, d := range []string{"inbox", "notes", "journal", "quarantine"} {
		if err := os.MkdirAll(filepath.Join(world, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	s, _, err := store.Open(filepath.Join(root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{core.Genesis{OrganismID: "async-run", SoftIdentity: "curious"}}, nil, true); err != nil {
		t.Fatal(err)
	}
	evs := []core.Event{core.Genesis{OrganismID: "async-run", SoftIdentity: "curious"}}
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	sess := session.New(cfg, st)
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	r := New(cfg, sess, s, world, clk)
	t.Cleanup(func() { _ = s.Close() })
	return &asyncHarness{root: root, world: world, cfg: cfg, st: s, sess: sess, clk: clk, r: r}
}

// Async delivery end-to-end: processRequest logs the plan, reserves the lease,
// logs EffectStarted, runs in the background; a later Tick drains the result into
// EffectDone, releases the lease, writes the journal, and replay equals live.
func TestAsyncEffectLifecycleAndReplay(t *testing.T) {
	h := newAsyncHarness(t)
	req := core.EffectRequested{ID: "e-0000000000000b01", Type: "write-journal", KindName: "self", Delivery: core.DeliveryAsync}
	if err := h.r.processRequest(req, h.clk.Now()); err != nil {
		t.Fatalf("processRequest async: %v", err)
	}
	stateDir := filepath.Join(h.root, "state")
	if h.sess.St.ActiveEffectID != req.ID || h.sess.St.EffectsStarted != 1 || h.sess.St.Planned != 1 {
		t.Fatalf("async start not folded: active=%q started=%d planned=%d",
			h.sess.St.ActiveEffectID, h.sess.St.EffectsStarted, h.sess.St.Planned)
	}
	if !effect.LeaseExists(stateDir, req.ID) {
		t.Fatal("reserve lease should exist while async effect is in flight")
	}
	for i := 0; i < 1000 && h.sess.St.ActiveEffectID != ""; i++ {
		time.Sleep(time.Millisecond)
		if err := h.r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick while draining: %v", err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if h.sess.St.ActiveEffectID != "" {
		t.Fatal("async effect did not complete")
	}
	if h.sess.St.JournalCount != 1 {
		t.Fatalf("expected 1 journal after async EffectDone, got %d", h.sess.St.JournalCount)
	}
	if effect.LeaseExists(stateDir, req.ID) {
		t.Fatal("lease should be released after async completion")
	}
	if _, err := os.Stat(filepath.Join(h.world, "journal", req.ID+".md")); err != nil {
		t.Fatalf("async effect did not write journal: %v", err)
	}
	recs, err := store.ReadSequenced(filepath.Join(stateDir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	seen := map[string]bool{}
	for _, r := range recs {
		evs = append(evs, r.Event)
		switch r.Event.(type) {
		case core.EffectPlanned:
			seen["planned"] = true
		case core.EffectStarted:
			seen["started"] = true
		case core.EffectDone:
			seen["done"] = true
		}
	}
	for _, k := range []string{"planned", "started", "done"} {
		if !seen[k] {
			t.Fatalf("async log missing %s record", k)
		}
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatal("live state != full replay after async effect")
	}
}

// A failed async effect logs EffectDone{OK:false} + Halted{HaltVeto} together,
// releases its lease, halts, and stays replay-equal.
func TestAsyncEffectFailureHaltsAndReleasesLease(t *testing.T) {
	h := newAsyncHarness(t)
	req := core.EffectRequested{ID: "e-0000000000000b02", Type: "write-journal", KindName: "self", Delivery: core.DeliveryAsync}
	// Pre-create a conflicting journal so the async Run fails with a denial.
	conflict := filepath.Join(h.world, "journal", req.ID+".md")
	if err := os.WriteFile(conflict, []byte("conflicting content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := h.r.processRequest(req, h.clk.Now()); err != nil {
		t.Fatalf("processRequest async: %v", err)
	}
	var gotErr error
	for i := 0; i < 1000; i++ {
		time.Sleep(time.Millisecond)
		if err := h.r.Tick(h.clk.Now()); err != nil {
			gotErr = err
			break
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if gotErr == nil || !strings.Contains(gotErr.Error(), "halted: effect failed") {
		t.Fatalf("expected halted effect-failed error, got %v", gotErr)
	}
	if h.sess.St.Mode != core.ModeHalt || h.sess.St.ActiveEffectID != "" {
		t.Fatalf("failed async state: mode=%d active=%q", h.sess.St.Mode, h.sess.St.ActiveEffectID)
	}
	if effect.LeaseExists(h.root+string(filepath.Separator)+"state", req.ID) {
		t.Fatal("failed async effect must release its lease")
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	sawVeto := false
	for _, r := range recs {
		evs = append(evs, r.Event)
		if h, ok := r.Event.(core.Halted); ok && h.Reason == core.HaltVeto {
			sawVeto = true
		}
	}
	if !sawVeto {
		t.Fatal("failed async effect must log Halted{HaltVeto}")
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatal("live state != full replay after failed async effect")
	}
}

// A pre-existing reserve lease refuses a second overlapping execution.
func TestAsyncLeaseConflictHaltsVeto(t *testing.T) {
	h := newAsyncHarness(t)
	req := core.EffectRequested{ID: "e-0000000000000b03", Type: "write-journal", KindName: "self", Delivery: core.DeliveryAsync}
	stateDir := filepath.Join(h.root, "state")
	if err := effect.ReserveLease(stateDir, req.ID, h.clk.Now(), time.Minute); err != nil {
		t.Fatal(err)
	}
	err := h.r.processRequest(req, h.clk.Now())
	if err == nil || !strings.Contains(err.Error(), "halted:") {
		t.Fatalf("lease conflict should halt, got %v", err)
	}
	if h.sess.St.Mode != core.ModeHalt {
		t.Fatalf("lease conflict must halt, mode=%d", h.sess.St.Mode)
	}
	// The plan record was logged before the lease failure; no EffectStarted may exist.
	recs, err2 := store.ReadSequenced(filepath.Join(stateDir, "events.log"))
	if err2 != nil {
		t.Fatal(err2)
	}
	for _, r := range recs {
		if _, ok := r.Event.(core.EffectStarted); ok {
			t.Fatal("EffectStarted must not be logged when lease reservation failed")
		}
	}
}
