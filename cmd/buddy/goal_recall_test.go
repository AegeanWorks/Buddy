package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoalLifecycleAndRecallDocs(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	p := &paths{dir: stateDir, world: world}

	// Add a generated-id goal; state folds it and persists via the log.
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-add", "Keep sleeping well"}); err != nil {
		t.Fatal(err)
	}
	_, st, _, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Goals) != 1 {
		t.Fatalf("expected 1 goal, got %d", len(st.Goals))
	}
	g := st.Goals[0]
	if !strings.HasPrefix(g.ID, "g-") || g.Text != "Keep sleeping well" || g.Provenance != "operator" || g.Mutability != "fixed" {
		t.Fatalf("unexpected generated goal: %+v", g)
	}

	// Replace the same id with adjustable mutability.
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-add", "Rest often", "-id", g.ID, "-mutability", "adjustable"}); err != nil {
		t.Fatal(err)
	}
	_, st, _, err = readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Goals) != 1 || st.Goals[0].Text != "Rest often" || st.Goals[0].Mutability != "adjustable" {
		t.Fatalf("goal upsert failed: %+v", st.Goals)
	}

	// Invalid operator input is rejected as usage.
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-add", "bad\nline"}); err == nil {
		t.Fatal("goal text with control chars must be rejected")
	} else {
		var ue usageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected usageError, got %T: %v", err, err)
		}
	}
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-add", "ok", "-mutability", "wild"}); err == nil {
		t.Fatal("invalid mutability must be rejected")
	}

	// Recall gathers journal, notes, and folded goals; recall command ranks them.
	if err := os.WriteFile(filepath.Join(world, "journal", "e1.md"), []byte("slept well after noticing the inbox"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(world, "notes", "n1.md"), []byte("rest and sleep notes"), 0o644); err != nil {
		t.Fatal(err)
	}
	docs, err := collectDocs(p)
	if err != nil {
		t.Fatal(err)
	}
	sources := map[string]int{}
	for _, d := range docs {
		sources[d.Source]++
	}
	if sources["journal"] != 1 || sources["notes"] < 1 || sources["goal"] != 1 {
		t.Fatalf("collectDocs sources = %v, want journal=1 notes>=1 goal=1", sources)
	}
	if err := doRecall([]string{"-dir", stateDir, "-world", world, "-q", "Rest often", "-n", "2"}); err != nil {
		t.Fatalf("doRecall: %v", err)
	}

	// Retire removes the goal; retiring again reports no such goal.
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-retire", g.ID}); err != nil {
		t.Fatal(err)
	}
	_, st, _, err = readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Goals) != 0 {
		t.Fatalf("goal not retired: %+v", st.Goals)
	}
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-retire", g.ID}); err == nil {
		t.Fatal("retiring a missing goal should error")
	}
	// Listing works and reporting with no goals is accepted.
	if err := doGoal([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatalf("goal list: %v", err)
	}
}
