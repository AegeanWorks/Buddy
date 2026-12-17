package main

import (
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
	if err := doSimulate([]string{"-dir", state, "-world", world, "-n", "200"}); err != nil {
		t.Fatal(err)
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	var lastTick int64
	for _, r := range recs {
		if tk, ok := r.Event.(core.Tick); ok {
			lastTick = tk.Ts
		}
	}
	if lastTick == 0 {
		t.Fatal("no ticks logged")
	}
	if limit := time.Now().UnixMilli() + 1000; lastTick > limit {
		t.Fatalf("last simulated tick %d is >1s in the future (now %d)", lastTick, time.Now().UnixMilli())
	}
}
