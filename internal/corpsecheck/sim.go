package corpsecheck

import (
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
)

// Arm selects which behaviour to simulate.
type Arm int

const (
	ArmLive Arm = iota
	ArmDead
	ArmMetronome
)

// Simulate runs an arm entirely in memory (no disk) and returns a trace.
// novelEvery > 0 injects a fresh inbox item every N ticks (exercises noticing).
func Simulate(cfg config.Config, arm Arm, ticks int, novelEvery int) []Sample {
	return SimulateSeeded(cfg, arm, ticks, novelEvery, "sim")
}

// SimulateSeeded is Simulate with an explicit organism ID ("seed"). Different IDs
// change the deterministic idle-window jitter, so running several seeds proves the
// aliveness gate is not tuned to one trajectory.
func SimulateSeeded(cfg config.Config, arm Arm, ticks int, novelEvery int, seed string) []Sample {
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	st := core.NewState()
	st.OrganismID = seed
	sess := session.New(cfg, st)
	samples := make([]Sample, 0, ticks)
	prevMode := core.ModeAwake

	for i := 0; i < ticks; i++ {
		now := clk.Now()
		evs := []core.Event{}
		if novelEvery > 0 && i%novelEvery == 0 {
			evs = append(evs, core.Perceived{Source: "inbox", Hash: hashOf(i), Size: 10, IsNovel: true})
		}
		evs = append(evs, core.Tick{Ts: now.UnixMilli(), Dt: int64(500 * time.Millisecond)})
		_, emitted, reqs := sess.Advance(evs)
		if len(emitted) > 0 {
			sess.Advance(emitted)
		}

		action := sess.St.LastAction
		mode := sess.St.Mode

		// A "sleep action" is the transition into sleep, not every asleep tick.
		// While asleep and not transitioning, it is idle (no action).
		if arm == ArmLive {
			if mode == core.ModeAsleep && prevMode != core.ModeAsleep {
				action = core.ActionSleep
			} else if mode == core.ModeAsleep {
				action = core.ActionIdle
			}
		}
		prevMode = mode

		// Apply arms by overriding the observed/effective action.
		switch arm {
		case ArmDead:
			action = core.ActionIdle
		case ArmMetronome:
			if i%40 == 0 {
				action = core.ActionSelf
			} else {
				action = core.ActionIdle
			}
		}

		// For the live arm, execute requests so curiosity can be satisfied etc.
		if arm == ArmLive {
			for _, r := range reqs {
				done := core.EffectDone{ID: r.ID, OK: true, Hash: "h" + r.ID, Path: "mem"}
				_, em, _ := sess.Advance([]core.Event{done})
				if len(em) > 0 {
					sess.Advance(em)
				}
			}
		}

		samples = append(samples, Sample{Action: action, Mode: mode, TsMs: now.UnixMilli()})
		clk.Advance(500 * time.Millisecond)
	}
	return samples
}

// hashOf returns a distinct pseudo-hash per index (deterministic, no RNG).
func hashOf(i int) string {
	// simple deterministic distinct string
	return "h" + itoa(i)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}
