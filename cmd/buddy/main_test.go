package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
)

// Read-only commands must never write to the log. An orphan EffectPlanned (crash
// mid-effect, artifact present) is reconciled only by the write path (run/simulate)
// â€” status/self/narrative must leave the log untouched, and the write path must
// only reconcile while holding the state-dir lock.
func TestReadModelDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate a crashed run: the journal artifact exists and the plan is logged,
	// but no EffectDone was written.
	eff := effect.New(world)
	body := "2026-01-01T00:00:00Z | noticed self | felt energy=0.1 curiosity=0.2 | chose self | because idle\n"
	req := core.EffectRequested{ID: "e-0000000000000a01", Type: "write-journal", KindName: "self"}
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatal(err)
	}
	if r := eff.Run(req, plan, body); !r.OK {
		t.Fatalf("run effect: %+v", r)
	}

	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, _, err := store.Open(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "ro-test"},
		core.EffectPlanned{ID: plan.ID, Type: plan.Type, Path: plan.Path, ContentHash: plan.ContentHash},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	p := &paths{dir: stateDir, world: world}
	before, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}

	// Read-only path: must not write, even though an orphan is present.
	_, _, recs, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != len(before) {
		t.Fatalf("readModel changed record count: %d -> %d", len(before), len(recs))
	}
	afterRead, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRead) != len(before) {
		t.Fatalf("readModel wrote to the log: %d -> %d records", len(before), len(afterRead))
	}

	// Write path (caller holds the lock): reconciles the orphan with one record.
	lock, err := store.AcquireLock(filepath.Join(stateDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	_, st, s2, err := loadWrite(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if len(st.JournalRefs) != 1 {
		t.Fatalf("loadWrite should reconcile the orphan: journalRefs=%d", len(st.JournalRefs))
	}
	final, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(final) != len(before)+1 {
		t.Fatalf("expected exactly one reconciliation record: %d -> %d", len(before), len(final))
	}
}

// A torn tail (crash mid-write) is recovered by the write path: store.Open cuts it
// off and loadWrite logs a LogTruncated event (the one sanctioned cut). The read
// path tolerates the torn tail WITHOUT writing or truncating.
func TestTornTailRecoveredAndLogged(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := &paths{dir: stateDir, world: world}

	s, _, err := store.Open(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "torn"},
		core.Tick{Ts: 1, Dt: 1},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// append a torn partial record (crash mid-write)
	raw, err := os.ReadFile(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	torn := []byte(`{"seq":3,"type":"Tick","payload":{"ts":2`)
	if err := os.WriteFile(eventsPath(stateDir), append(raw, torn...), 0o644); err != nil {
		t.Fatal(err)
	}

	// read path: returns the valid prefix, does NOT truncate the file
	_, _, recs, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("readModel should return the 2 valid records, got %d", len(recs))
	}
	afterRead, err := os.ReadFile(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRead) != len(raw)+len(torn) {
		t.Fatalf("readModel must not truncate the log")
	}

	// write path (under the lock): truncates the torn tail and logs LogTruncated
	lock, err := store.AcquireLock(filepath.Join(stateDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	_, st, s2, err := loadWrite(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if st.LogTruncations != 1 {
		t.Fatalf("expected LogTruncations=1 after torn-tail boot, got %d", st.LogTruncations)
	}
	final, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	last := final[len(final)-1]
	if last.Kind != "LogTruncated" {
		t.Fatalf("expected the last record to be LogTruncated, got %s", last.Kind)
	}
}

// checkConfigHash: matching hash passes, mismatch fails, legacy empty hash passes.
func TestCheckConfigHash(t *testing.T) {
	cfg := config.Default()
	h, err := cfg.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkConfigHash(cfg, []core.Event{core.Genesis{OrganismID: "b", ConfigHash: h}}); err != nil {
		t.Fatalf("matching hash must pass: %v", err)
	}
	if err := checkConfigHash(cfg, []core.Event{core.Genesis{OrganismID: "b", ConfigHash: "other"}}); err == nil {
		t.Fatal("mismatched hash must fail")
	}
	if err := checkConfigHash(cfg, []core.Event{core.Genesis{OrganismID: "b"}}); err != nil {
		t.Fatalf("legacy empty hash must pass: %v", err)
	}
	// A log must begin with Genesis: a chain without one has no immutable config.
	if err := checkConfigHash(cfg, []core.Event{core.Tick{Ts: 1, Dt: 1}}); err == nil {
		t.Fatal("log without a leading Genesis must fail")
	}
	if err := checkConfigHash(cfg, nil); err == nil {
		t.Fatal("empty log must fail")
	}
}

// Simulated ticks must land at ~real now, not in the future: otherwise `status`
// reports a false "clock jumped; tick timestamps are in the future" afterwards.
func TestSimulateDoesNotStampFutureTicks(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	before := time.Now().UnixMilli()
	const n = 200
	if err := doSimulate([]string{"-dir", state, "-world", world, "-n", "200"}); err != nil {
		t.Fatal(err)
	}
	after := time.Now().UnixMilli()
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	var ticks []int64
	for _, r := range recs {
		if tk, ok := r.Event.(core.Tick); ok {
			ticks = append(ticks, tk.Ts)
		}
	}
	if len(ticks) == 0 {
		t.Fatal("no ticks logged")
	}
	for i := 1; i < len(ticks); i++ {
		if ticks[i] < ticks[i-1] {
			t.Fatalf("tick timestamps not monotonic at %d: %d < %d", i, ticks[i], ticks[i-1])
		}
	}
	safeAfter := after + 1000
	if ticks[len(ticks)-1] > safeAfter {
		t.Fatalf("last simulated tick %d is in the future (after %d)", ticks[len(ticks)-1], safeAfter)
	}
	// 200 ticks * 500 ms: the first tick must be backdated near before - 99.5s.
	if minFirst := before - int64(n)*500 - 5000; ticks[0] < minFirst {
		t.Fatalf("first simulated tick %d is too far in the past (min %d)", ticks[0], minFirst)
	}
}

// Simulate must accept a single tick (the span check applies only for n > 1).
func TestSimulateAcceptsSingleTick(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	if err := doSimulate([]string{"-dir", state, "-world", world, "-n", "1"}); err != nil {
		t.Fatalf("simulate -n 1 must be accepted: %v", err)
	}
}

// Flag/argument validation failures are usage errors (exit 2 in main), never the
// generic runtime failure path (exit 1).
func TestCLIValidationReturnsUsageError(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		fn   func([]string) error
		args []string
	}{
		{"tail negative", doTail, []string{"-dir", state, "-n", "-5"}},
		{"simulate negative n", doSimulate, []string{"-dir", state, "-world", world, "-n", "-3"}},
		{"simulate zero dt", doSimulate, []string{"-dir", state, "-world", world, "-dt", "0"}},
		{"simulate dt overflow", doSimulate, []string{"-dir", state, "-world", world, "-dt", "9000000000000000"}},
		{"run negative ticks", doRun, []string{"-dir", state, "-world", world, "-ticks", "-1"}},
		{"corpse cancel ticks", doCorpseCheck, []string{"-dir", state, "-ticks", "0"}},
		{"corpse novel negative", doCorpseCheck, []string{"-dir", state, "-novel-every", "-1"}},
		{"stray positional", doStatus, []string{"-dir", state, "extra"}},
	}
	for _, tc := range cases {
		err := tc.fn(tc.args)
		if err == nil {
			t.Errorf("%s: expected an error", tc.name)
			continue
		}
		var ue usageError
		if !errors.As(err, &ue) {
			t.Errorf("%s: expected usageError, got %T %v", tc.name, err, err)
		}
	}
}
