package main

import (
	"os"
	"path/filepath"
	"testing"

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
