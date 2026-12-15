package safety_test

import (
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/safety"
)

func TestGovernorAllowsAndVetoes(t *testing.T) {
	cfg := config.Default()
	cfg.EffectsPerMin = 2
	g := safety.New(cfg, time.Unix(1000, 0))
	req := core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal"}
	now := time.Unix(1000, 0)
	if err := g.Allow(core.EffectRequested{Type: "run-command"}, now); err == nil {
		t.Fatal("unknown effect type must be vetoed")
	}
	if err := g.Allow(req, now); err != nil {
		t.Fatalf("1st allow: %v", err)
	}
	if err := g.Allow(req, now); err != nil {
		t.Fatalf("2nd allow: %v", err)
	}
	if err := g.Allow(req, now); err == nil {
		t.Fatal("3rd within the minute should be vetoed")
	}
	// A minute later the window resets.
	if err := g.Allow(req, now.Add(time.Minute)); err != nil {
		t.Fatalf("after a minute the window should reset: %v", err)
	}
}

// A backward clock jump must not freeze the minute window (previously the elapsed
// time went negative, so the window never reset and every effect was vetoed).
func TestGovernorBackwardClockResetsWindow(t *testing.T) {
	cfg := config.Default()
	cfg.EffectsPerMin = 1
	g := safety.New(cfg, time.Unix(10_000, 0))
	req := core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal"}
	t0 := time.Unix(10_000, 0)
	if err := g.Allow(req, t0); err != nil {
		t.Fatalf("allow: %v", err)
	}
	// clock jumps backward
	earlier := t0.Add(-time.Hour)
	if err := g.Allow(req, earlier); err != nil {
		t.Fatalf("backward jump must reset the window, got %v", err)
	}
}
