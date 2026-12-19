package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

func captureCLI(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		rOut.Close()
		wOut.Close()
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = wOut, wErr
	defer func() {
		os.Stdout, os.Stderr = oldOut, oldErr
	}()
	callErr := fn()
	_ = wOut.Close()
	_ = wErr.Close()
	outBytes, _ := io.ReadAll(rOut)
	errBytes, _ := io.ReadAll(rErr)
	_ = rOut.Close()
	_ = rErr.Close()
	return string(outBytes) + string(errBytes), callErr
}

func TestLLMSurfacesAndErrorsDoNotLeakPromptOrKey(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "60", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatalf("init --llm: %v", err)
	}
	const id = "t-0123456789abcdef"
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	func() {
		s, _, err := store.Open(eventsPath(state))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := s.AppendGroup([]core.Event{
			core.Tick{Ts: 1000, Dt: 0},
			core.ThinkRequested{ID: id, RequestTick: 1, DeadlineMs: 99000, NextDueAwakeS: 300},
			core.ThinkCompleted{
				ID: id, Recommendation: core.LLMRecommendationSelf, Confidence: 0.75,
				Reason: core.LLMReasonIdleAlignment, Model: "test-model", PromptSHA256: hash,
				InputTokens: 4, OutputTokens: 2, DurationMs: 9,
			},
		}, nil, true); err != nil {
			t.Fatal(err)
		}
	}()
	key := "unit-surface-key"
	t.Setenv("BUDDY_LLM_URL", "")
	t.Setenv("BUDDY_LLM_MODEL", "test-model")
	t.Setenv("BUDDY_LLM_API_KEY", key)

	commands := []struct {
		name string
		fn   func() error
		want string
	}{
		{"status", func() error { return doStatus([]string{"-dir", state, "-world", world}) }, "llm"},
		{"tail", func() error { return doTail([]string{"-dir", state, "-world", world, "-n", "20"}) }, "ThinkCompleted"},
		{"self", func() error { return doSelf([]string{"-dir", state, "-world", world}) }, "think:"},
		{"narrative", func() error { return doNarrative([]string{"-dir", state, "-world", world}) }, "advisory model"},
	}
	for _, cmd := range commands {
		out, err := captureCLI(t, cmd.fn)
		if err != nil {
			t.Fatalf("%s: %v", cmd.name, err)
		}
		if !strings.Contains(out, cmd.want) {
			t.Fatalf("%s output missing %q:\n%s", cmd.name, cmd.want, out)
		}
		for _, bad := range []string{key, "allowed_recommendations", "supersecret", "Bearer "} {
			if strings.Contains(out, bad) {
				t.Fatalf("%s output leaked %q:\n%s", cmd.name, bad, out)
			}
		}
	}

	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	_, err = newThinker(cfg)
	if err == nil || !strings.Contains(err.Error(), "BUDDY_LLM_URL") {
		t.Fatalf("newThinker error = %v, want missing URL", err)
	}
	if strings.Contains(err.Error(), key) {
		t.Fatalf("provider error leaked API key: %v", err)
	}
}
