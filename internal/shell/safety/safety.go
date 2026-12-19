// Package safety is the shell governor: it sanctions effects and enforces rate
// limits. The core proposes; the shell disposes.
package safety

import (
	"context"
	"fmt"
	"os"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

type Governor struct {
	cfg         config.Config
	windowStart time.Time
	windowCount int
}

func New(cfg config.Config, now time.Time) *Governor {
	return &Governor{cfg: cfg, windowStart: now}
}

// Allow sanctions an effect, enforcing effects-per-minute. A non-nil error vetoes
// the effect (the runner turns that into a logged Halt).
func (g *Governor) Allow(req core.EffectRequested, now time.Time) error {
	switch req.Type {
	case "write-journal":
	case "write-message":
		if !core.ValidPeerID(req.To) {
			return fmt.Errorf("invalid message target %q", req.To)
		}
	default:
		return fmt.Errorf("effect type %q not allowlisted", req.Type)
	}
	switch req.Delivery {
	case core.DeliveryInlineTrusted, core.DeliveryAsync:
		// inline trusted journal and async journal deliveries are allowlisted.
	default:
		return fmt.Errorf("delivery class %d not permitted for effect type %q (egress boundary not configured)", req.Delivery, req.Type)
	}
	// A backward clock jump must not freeze the minute window forever.
	if now.Before(g.windowStart) || now.Sub(g.windowStart) >= time.Minute {
		g.windowStart = now
		g.windowCount = 0
	}
	if g.windowCount >= g.cfg.EffectsPerMin {
		return fmt.Errorf("effects/min budget exceeded (%d)", g.cfg.EffectsPerMin)
	}
	g.windowCount++
	return nil
}

// PollKillFile watches for the operator kill-switch file and signals once on
// out. It polls (not fsnotify) for cross-platform/Windows parity, checks once
// before waiting, and exits promptly when ctx is cancelled; the caller waits for
// it before releasing the state-dir lock.
func PollKillFile(ctx context.Context, path string, interval time.Duration, out chan<- struct{}) {
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}
	exists := func() bool {
		_, err := os.Stat(path)
		return err == nil
	}
	signal := func() {
		select {
		case out <- struct{}{}:
		default:
		}
	}
	if exists() {
		signal()
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if exists() {
				signal()
				return
			}
		}
	}
}
