// Package run wires the pure core to the shell: perceive -> reduce -> govern ->
// effect, with the store logging every event before effects run. It is the only
// place that touches both sides, and it never mutates state outside Reduce.
package run

import (
	"fmt"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/perceive"
	"buddy/internal/shell/safety"
	"buddy/internal/shell/store"
)

type Runner struct {
	cfg   config.Config
	sess  *session.Session
	store *store.Store
	perc  *perceive.Perceiver
	eff   *effect.Effector
	gov   *safety.Governor
	clk   clock.Clock
	last  time.Time
}

func New(cfg config.Config, sess *session.Session, st *store.Store, world string, clk clock.Clock) *Runner {
	now := clk.Now()
	return &Runner{
		cfg:   cfg,
		sess:  sess,
		store: st,
		perc:  perceive.New(world, cfg),
		eff:   effect.New(world),
		gov:   safety.New(cfg, now),
		clk:   clk,
		last:  now,
	}
}

// Tick runs one iteration at time now. It returns a non-nil error only on a fatal
// append failure (the caller should shut down with a non-zero exit).
func (r *Runner) Tick(now time.Time) error {
	sensed := r.perc.Sense()
	evs := make([]core.Event, 0, len(sensed)+1)
	evs = append(evs, sensed...)
	dt := now.Sub(r.last)
	if dt < 0 {
		dt = 0
	}
	r.last = now
	evs = append(evs, core.Tick{Ts: now.UnixMilli(), Dt: int64(dt)})

	_, emitted, reqs := r.sess.Advance(evs)
	fsync := len(reqs) > 0
	if err := r.store.AppendGroup(evs, emitted, fsync); err != nil {
		return fmt.Errorf("append: %w", err)
	}
	if len(reqs) > 1 {
		return r.halt(core.HaltCaps, "too many effects in one tick", now)
	}
	for _, req := range reqs {
		if err := r.gov.Allow(req, now); err != nil {
			return r.halt(core.HaltVeto, err.Error(), now)
		}
		body := r.render(req, now)
		plan, err := r.eff.Plan(req, body)
		if err != nil {
			return r.halt(core.HaltVeto, err.Error(), now)
		}
		// Log the plan BEFORE running (crash-safe recovery by hash).
		if err := r.store.AppendGroup([]core.Event{plan}, nil, true); err != nil {
			return fmt.Errorf("append plan: %w", err)
		}
		_, _, _ = r.sess.Advance([]core.Event{plan})
		res := r.eff.Run(req, plan, body)
		done := core.EffectDone{ID: req.ID, OK: res.OK, Path: res.Path, Hash: res.Hash, Reason: res.Reason}
		_, em2, _ := r.sess.Advance([]core.Event{done})
		if err := r.store.AppendGroup([]core.Event{done}, em2, true); err != nil {
			return fmt.Errorf("append done (effect ran): %w", err)
		}
	}
	return nil
}

func (r *Runner) halt(reason core.HaltReason, why string, now time.Time) error {
	h := core.Halted{Reason: reason}
	_, em, _ := r.sess.Advance([]core.Event{h})
	if err := r.store.AppendGroup([]core.Event{h}, em, true); err != nil {
		return fmt.Errorf("halt append: %w", err)
	}
	return fmt.Errorf("halted: %s (%s)", why, reasonString(reason))
}

func reasonString(r core.HaltReason) string {
	switch r {
	case core.HaltVeto:
		return "veto"
	case core.HaltCaps:
		return "caps"
	case core.HaltBudget:
		return "budget"
	case core.HaltAppend:
		return "append"
	case core.HaltCorruption:
		return "corruption"
	case core.HaltKillSwitch:
		return "killswitch"
	default:
		return "unknown"
	}
}

func (r *Runner) render(req core.EffectRequested, now time.Time) string {
	st := r.sess.St
	ts := now.UTC().Format(time.RFC3339)
	switch req.KindName {
	case "noticed":
		return fmt.Sprintf("%s | noticed %s | felt energy=%.2f curiosity=%.2f | chose noticed | because novel item\n",
			ts, shortHash(st.LastNoticed), st.Energy.Deficit, st.Curiosity.Deficit)
	case "self":
		return fmt.Sprintf("%s | noticed self | felt energy=%.2f curiosity=%.2f | chose self | because idle\n",
			ts, st.Energy.Deficit, st.Curiosity.Deficit)
	default:
		return fmt.Sprintf("%s | journal %s\n", ts, req.ID)
	}
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}
