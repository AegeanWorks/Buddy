// Package safety is the shell governor: it sanctions effects and enforces rate
// limits. The core proposes; the shell disposes.
package safety

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

var effectIDRe = regexp.MustCompile(`^e-[0-9a-f]{16}$`)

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
		if req.To != "" {
			return fmt.Errorf("write-journal must not carry a message target")
		}
		switch req.Delivery {
		case core.DeliveryInlineTrusted, core.DeliveryAsync:
		default:
			return fmt.Errorf("delivery class %d not permitted for write-journal (egress is closed until the redaction boundary exists)", req.Delivery)
		}
	case "write-message":
		if !core.ValidPeerID(req.To) {
			return fmt.Errorf("invalid message target %q", req.To)
		}
		if req.Delivery != core.DeliveryInlineTrusted {
			return fmt.Errorf("delivery class %d not permitted for write-message (inline trusted only)", req.Delivery)
		}
	case core.WorldEffectRequest:
		// World requests are closed, targetless, task-hash-addressed effects that
		// exist only when a world adapter is configured for this organism.
		// Workspace requests are inline file artifacts; HTTP requests are async
		// (network I/O never blocks a tick).
		switch g.cfg.WorldAdapter {
		case config.WorldAdapterWorkspace:
			if req.To != "" || req.Delivery != core.DeliveryInlineTrusted || !core.ValidTaskHash(req.TaskHash) {
				return fmt.Errorf("%s must be inline, targetless and carry a valid task hash", req.Type)
			}
		case config.WorldAdapterHTTP:
			if req.To != "" || req.Delivery != core.DeliveryAsync || !core.ValidTaskHash(req.TaskHash) {
				return fmt.Errorf("%s must be async, targetless and carry a valid task hash", req.Type)
			}
		default:
			return fmt.Errorf("effect type %q requires a configured world adapter", req.Type)
		}
	default:
		return fmt.Errorf("effect type %q not allowlisted", req.Type)
	}
	if !effectIDRe.MatchString(req.ID) {
		return fmt.Errorf("invalid effect id %q", req.ID)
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
		if err == nil {
			return true
		}
		// Fail closed on unexpected stat errors (permissions, IO) rather than
		// mistaking an unreadable kill path for "no kill requested".
		return !os.IsNotExist(err)
	}
	signal := func() {
		select {
		case out <- struct{}{}:
		case <-ctx.Done():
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
			select {
			case <-ctx.Done():
				return
			default:
			}
			if exists() {
				signal()
				return
			}
		}
	}
}
