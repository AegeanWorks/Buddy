package main

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/shell/store"
)

func TestDoRunLLMPreflightFailsBeforeBriefing(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "60", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatalf("init --llm: %v", err)
	}
	t.Setenv("BUDDY_LLM_URL", "")
	t.Setenv("BUDDY_LLM_MODEL", "")
	err := doRun([]string{"-dir", state, "-world", world, "-ticks", "1"})
	if err == nil || !strings.Contains(err.Error(), "BUDDY_LLM_URL") {
		t.Fatalf("doRun error = %v, want missing BUDDY_LLM_URL", err)
	}
	var he hintError
	if !errors.As(err, &he) || !strings.Contains(he.fix, "BUDDY_LLM_URL") {
		t.Fatalf("doRun error should carry Fix hint, got %#v", err)
	}
	recs, rerr := store.ReadSequenced(eventsPath(state))
	if rerr != nil {
		t.Fatal(rerr)
	}
	if len(recs) != 1 || recs[0].Kind != "Genesis" {
		t.Fatalf("preflight failure must not touch the log; records=%v", recs)
	}
	entries, derr := store.ReadSequenced(eventsPath(state))
	_ = entries
	if derr != nil {
		t.Fatal(derr)
	}
}

func TestDoRunLLMPreflightValidEnvBuildsThinker(t *testing.T) {
	cfg, err := loadOrganismConfig(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLMEnabled {
		t.Fatal("default config should have LLM disabled")
	}
	thinker, err := newThinker(cfg)
	if err != nil || thinker != nil {
		t.Fatalf("disabled config thinker = %v, %v", thinker, err)
	}
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 60
	cfg.LLMTimeoutMs = 2000
	t.Setenv("BUDDY_LLM_URL", "http://127.0.0.1:8080/v1")
	t.Setenv("BUDDY_LLM_MODEL", "test-model")
	thinker, err = newThinker(cfg)
	if err != nil || thinker == nil {
		t.Fatalf("valid env thinker = %v, %v", thinker, err)
	}
}
