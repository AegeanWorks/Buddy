package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/shell/store"
)

func TestInitLLMRefusesExistingOrganism(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("fresh init: %v", err)
	}
	before, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	err = doInit([]string{"-dir", state, "-world", world, "-llm"})
	if err == nil || !strings.Contains(err.Error(), "already initialized") {
		t.Fatalf("init -llm on existing organism error = %v, want already initialized", err)
	}
	var he hintError
	if !errors.As(err, &he) || !strings.Contains(he.fix, "--force") {
		t.Fatalf("init -llm refusal should hint --force, got %#v", err)
	}
	after, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatalf("refused init changed log: %d -> %d", len(before), len(after))
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if cfg != config.Default() {
		t.Fatalf("refused init changed config: %+v", cfg)
	}
	if _, err := os.Stat(organismConfigPath(state)); err == nil {
		// A default config file is fine; it must remain LLM-disabled.
		t.Setenv("BUDDY_LLM_URL", "")
		t.Setenv("BUDDY_LLM_MODEL", "")
		if _, terr := newThinker(cfg); terr != nil || cfg.LLMEnabled {
			t.Fatalf("refused init enabled LLM: %+v %v", cfg, terr)
		}
	}
}
