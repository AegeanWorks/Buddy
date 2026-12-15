// Package run wires the pure core to the shell: perceive -> reduce -> govern ->
// effect, with the store logging every event before effects run. It is the only
// place that touches both sides, and it never mutates state outside Reduce.
package run

import (
	"fmt"
	"os"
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
	cfg      config.Config
	sess     *session.Session
	store    *store.Store
	perc     *perceive.Perceiver
	eff      *effect.Effector
	gov      *safety.Governor
	clk      clock.Clock
	last     time.Time
	interval time.Duration
	stalls   uint64
}

func New(cfg config.Config, sess *session.Session, st *store.Store, world string, clk clock.Clock) *Runner {
	now := clk.Now()
	return &Runner{
		cfg:      cfg,
		sess:     sess,
		store:    st,
		perc:     perceive.New(world, cfg),
		eff:      effect.New(world),
		gov:      safety.New(cfg, now),
		clk:      clk,
		last:     now,
		interval: 500 * time.Millisecond,
	}
}

// SetInterval lets the caller declare the intended cadence so the stall detector
// can flag gaps that exceed it (a zombie that ticks-but-crawls is a defect).
func (r *Runner) SetInterval(d time.Duration) {
	if d > 0 {
		r.interval = d
	}
}

// Stalls reports how many Awake ticks arrived late (> 2x interval).
func (r *Runner) Stalls() uint64 { return r.stalls }

// Tick runs one iteration at time now. It returns a non-nil error only on a fatal
// append failure (the caller should shut down with a non-zero exit).
func (r *Runner) Tick(now time.Time) error {
	// A halted or sealed organism must not tick: no appends, no self-tuning, no
	// sensing. It waits for an operator Resume (or a fresh state dir when sealed).
	if r.sess.St.Dead {
		return fmt.Errorf("halted: organism is sealed (Dead); waiting for a fresh state dir")
	}
	if r.sess.St.Mode == core.ModeHalt {
		return fmt.Errorf("halted: waiting for resume")
	}
	// Log-size cap: stop before the log fills the disk.
	if r.cfg.MaxLogBytes > 0 && r.store.Bytes() >= r.cfg.MaxLogBytes {
		return r.halt(core.HaltBudget, "log size cap reached", now)
	}
	if r.sess.St.Mode == core.ModeAwake && r.sess.St.TickCount > 0 && !r.last.IsZero() {
		gap := now.Sub(r.last)
		if gap > 2*r.interval {
			r.stalls++
			// Diagnostic stream only: a stall is a defect to surface, not a state
			// event (adding a non-state event to the log would break reducer-delta).
			fmt.Fprintf(os.Stderr, "warning: stalled %s (>2x interval %s) at tick %d\n",
				gap.Round(time.Millisecond), r.interval, r.sess.St.TickCount)
		}
	}
	sensed := r.perc.Sense()
	evs := make([]core.Event, 0, len(sensed)+1)
	evs = append(evs, sensed...)
	dt := now.Sub(r.last)
	if dt < 0 {
		dt = 0 // backward clock jump: dt clamped, and do NOT move the reference back
	}
	if !now.Before(r.last) {
		r.last = now
	}
	evs = append(evs, core.Tick{Ts: now.UnixMilli(), Dt: int64(dt)})

	_, emitted, reqs := r.sess.Advance(evs)
	fsync := len(reqs) > 0
	if err := r.store.AppendGroup(evs, emitted, fsync); err != nil {
		return fmt.Errorf("append: %w", err)
	}
	if len(emitted) > 0 {
		// Fold the reducer-emitted events into the live state exactly as replay
		// will: they are in the log, so the live fold must include them too
		// (otherwise, e.g., NovelIgnoredCount drifts from fold(log)).
		_, _, _ = r.sess.Advance(emitted)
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
	if r.sess.St.Mode == core.ModeHalt {
		return fmt.Errorf("halted: %s (%s)", why, reasonString(reason))
	}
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
