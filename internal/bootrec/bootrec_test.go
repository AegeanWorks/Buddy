package bootrec_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"buddy/internal/bootrec"
	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
)

// A crash between "effect ran" and "EffectDone logged" must be reconciled at
// boot: if the journal file exists with the planned hash, it is recovered.
func TestCrashBetweenEffectAndAppend(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()

	// Simulate a prior run that planned and wrote a journal, then crashed before
	// logging EffectDone.
	body := "2026-01-01T00:00:00Z | noticed h | felt energy=0.10 curiosity=0.20 | chose noticed | because novel item\n"
	eff := effect.New(world)
	req := core.EffectRequested{ID: "e-0000000000000c01", Type: "write-journal", KindName: "noticed"}
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatal(err)
	}
	if res := eff.Run(req, plan, body); !res.OK {
		t.Fatalf("effect run failed: %+v", res)
	}

	stPath := filepath.Join(root, "state", "events.log")
	s, _, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	// Log only the plan (no EffectDone) — the crash state.
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "buddy-crash"},
		core.EffectPlanned{ID: plan.ID, Type: plan.Type, Path: plan.Path, ContentHash: plan.ContentHash},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// Boot: reopen, replay, reconcile.
	s2, evs, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	state, _, _ := core.Reduce(cfg, core.NewState(), evs)
	sess := session.New(cfg, state)

	res, err := bootrec.Reconcile(sess, s2, evs, func(path, hash string) (bool, bool) { return effect.ArtifactMatches(path, hash), false })
	if err != nil {
		t.Fatal(err)
	}
	if res.Recovered != 1 || res.Orphaned != 0 {
		t.Fatalf("expected 1 recovered / 0 orphaned, got %d/%d", res.Recovered, res.Orphaned)
	}
	if len(sess.St.JournalRefs) != 1 {
		t.Fatalf("recovered journal should be in state, got %d refs", len(sess.St.JournalRefs))
	}

	// Reopen and confirm replay-equality: the recovery event is in the log.
	s3, evs3, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s3.Close()
	state3, _, _ := core.Reduce(cfg, core.NewState(), evs3)
	if len(state3.JournalRefs) != 1 {
		t.Fatalf("recovery not durable in log: %d refs", len(state3.JournalRefs))
	}
}

// An orphaned effect (artifact missing) must halt in the same recovery group:
// a denied/IO-failed effect cannot be silently converted into "continue awake".
func TestOrphanedEffectHaltsAndReplaysEqual(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	stPath := filepath.Join(root, "state", "events.log")
	s, _, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "buddy-orphan"},
		core.EffectPlanned{ID: "e-0000000000000f01", Type: "write-journal", Path: filepath.Join(world, "journal", "missing.md"), ContentHash: "h"},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s2, _, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	evs, _ := store.ReadSequenced(stPath)
	slice := make([]core.Event, 0, len(evs))
	for _, r := range evs {
		slice = append(slice, r.Event)
	}
	state, _, _ := core.Reduce(cfg, core.NewState(), slice)
	sess := session.New(cfg, state)
	res, err := bootrec.Reconcile(sess, s2, slice, func(string, string) (bool, bool) { return false, false })
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()
	if res.Recovered != 0 || res.Orphaned != 1 {
		t.Fatalf("expected 0 recovered / 1 orphaned, got %d/%d", res.Recovered, res.Orphaned)
	}
	if len(res.Orphans) != 1 || res.Orphans[0].ID != "e-0000000000000f01" {
		t.Fatalf("expected the orphaned effect id in Result, got %+v", res.Orphans)
	}
	if sess.St.Mode != core.ModeHalt {
		t.Fatalf("orphaned effect must halt the organism, got mode %d", sess.St.Mode)
	}
	recs, err := store.ReadSequenced(stPath)
	if err != nil {
		t.Fatal(err)
	}
	all := make([]core.Event, 0, len(recs))
	for _, r := range recs {
		all = append(all, r.Event)
	}
	replayed, _, _ := core.Reduce(cfg, core.NewState(), all)
	if !reflect.DeepEqual(replayed, sess.St) {
		t.Fatalf("live state differs from replay\n live=%+v\n replay=%+v", sess.St, replayed)
	}
}

// A planned effect whose path is outside world/journal (confinement denial, even
// if the file exists with matching hash) halts with HaltVeto at boot, and the
// outside file is never treated as recovered evidence.
func TestEscapingPlannedPathHaltsVeto(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "outside body"
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	outside := filepath.Join(root, "outside.md")
	if err := os.WriteFile(outside, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	stPath := filepath.Join(root, "state", "events.log")
	s, _, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "buddy-escape"},
		core.EffectPlanned{ID: "e-0000000000000e01", Type: "write-journal", Path: outside, ContentHash: hash},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2, evs, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	state, _, _ := core.Reduce(cfg, core.NewState(), evs)
	sess := session.New(cfg, state)
	res, err := bootrec.Reconcile(sess, s2, evs, func(path, h string) (bool, bool) {
		return effect.ArtifactCheck(world, path, h)
	})
	if err != nil {
		t.Fatal(err)
	}
	s2.Close()
	if res.Recovered != 0 || res.Orphaned != 1 {
		t.Fatalf("expected 0 recovered / 1 orphaned, got %d/%d", res.Recovered, res.Orphaned)
	}
	if !res.Denied {
		t.Fatal("expected Result.Denied for an escaping planned path")
	}
	recs, err := store.ReadSequenced(stPath)
	if err != nil {
		t.Fatal(err)
	}
	foundVeto := false
	for _, rec := range recs {
		if h, ok := rec.Event.(core.Halted); ok && h.Reason == core.HaltVeto {
			foundVeto = true
		}
	}
	if !foundVeto {
		t.Fatal("escaping planned path must halt with HaltVeto, not HaltAppend")
	}
}
