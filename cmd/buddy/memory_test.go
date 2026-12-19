package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestMemoryLifecycleRecallAndSelf(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	p := &paths{dir: stateDir, world: world}
	if err := doMemory([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatalf("listing empty memories: %v", err)
	}
	if err := doMemory([]string{"-dir", stateDir, "-world", world, "-add", "The sky is blue"}); err != nil {
		t.Fatal(err)
	}
	_, st, _, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Memories) != 1 {
		t.Fatalf("expected 1 memory, got %d", len(st.Memories))
	}
	m := st.Memories[0]
	if !strings.HasPrefix(m.ID, "m-") || m.Text != "The sky is blue" || m.Provenance != "operator" {
		t.Fatalf("unexpected generated memory: %+v", m)
	}
	// Upsert same id.
	if err := doMemory([]string{"-dir", stateDir, "-world", world, "-add", "The sea is green", "-id", m.ID}); err != nil {
		t.Fatal(err)
	}
	_, st, _, err = readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Memories) != 1 || st.Memories[0].Text != "The sea is green" {
		t.Fatalf("memory upsert failed: %+v", st.Memories)
	}
	// Invalid input is rejected as usage.
	if err := doMemory([]string{"-dir", stateDir, "-world", world, "-add", "bad\nline"}); err == nil {
		t.Fatal("memory text with control chars must be rejected")
	} else {
		var ue usageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected usageError, got %T: %v", err, err)
		}
	}
	if err := doMemory([]string{"-dir", stateDir, "-world", world, "-add", "x", "-forget", "m-1"}); err == nil {
		t.Fatal("-add and -forget must be mutually exclusive")
	}
	// Recall gathers active memories as source "memory".
	docs, err := collectDocs(p)
	if err != nil {
		t.Fatal(err)
	}
	foundMemory := false
	for _, d := range docs {
		if d.Source == "memory" && d.Text == "The sea is green" {
			foundMemory = true
		}
	}
	if !foundMemory {
		t.Fatalf("collectDocs did not include persistent memory: %+v", docs)
	}
	if err := doRecall([]string{"-dir", stateDir, "-world", world, "-q", "sea"}); err != nil {
		t.Fatal(err)
	}
	// Self surfaces the memory.
	if err := doSelf([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	// Forget removes active memory; forgetting a missing id errors.
	if err := doMemory([]string{"-dir", stateDir, "-world", world, "-forget", m.ID}); err != nil {
		t.Fatal(err)
	}
	_, st, _, err = readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Memories) != 0 {
		t.Fatalf("memory not forgotten: %+v", st.Memories)
	}
	if err := doMemory([]string{"-dir", stateDir, "-world", world, "-forget", m.ID}); err == nil {
		t.Fatal("forgetting a missing memory should error")
	}
	if err := doMemory([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatalf("memory list after forget: %v", err)
	}
}
