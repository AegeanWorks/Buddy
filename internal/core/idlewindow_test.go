package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

// The idle window must be frozen for the duration of one idle episode. Earlier it
// was recomputed from tickCount every tick, so the target drifted under the
// forecast — the organism would predict "self-journal in N s" and then be
// preempted by sleep it hadn't foreseen. (Regression for the prediction-miss bug.)
func TestIdleWindowIsFrozenPerEpisode(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "stable"

	// First idle tick arms the window.
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 0, Dt: int64(500e6)}})
	if st.IdleWindowS == 0 {
		t.Fatal("idle window not armed on first idle tick")
	}
	armed := st.IdleWindowS

	// Many more idle ticks must not move it, even though tickCount changes.
	for i := 1; i < 50; i++ {
		st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i) * 500, Dt: int64(500e6)}})
		if st.IdleWindowS != armed {
			t.Fatalf("idle window drifted mid-episode: %.1f -> %.1f at tick %d", armed, st.IdleWindowS, i)
		}
	}

	// A completed action resets the episode so a fresh window is chosen.
	st.PendingNotice = ""
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.EffectDone{ID: "e", OK: true, Hash: "h"}})
	if st.IdleWindowS != 0 {
		t.Fatalf("idle window should reset after an action, got %.1f", st.IdleWindowS)
	}
}

// Forecast and behavior must use the same frozen window, so a predicted
// self-journal actually happens at the predicted time (no sleep surprise when
// timeToSleep is clearly later).
func TestForecastAndBehaviorShareWindow(t *testing.T) {
	cfg := config.Default()
	// Force the idle window well below the sleep horizon (~144s) so the correct
	// forecast is self-journal, not sleep.
	cfg.IdleAfterMinS = 20
	cfg.IdleAfterMaxS = 20
	st := core.NewState()
	st.OrganismID = "share"
	// Just started idling with low energy (sleep far away).
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 0, Dt: int64(500e6)}})

	p := core.PredictNext(cfg, st)
	if p.Action != core.ActionSelf {
		t.Fatalf("expected self-journal forecast with low energy, got %v", p.Action)
	}

	// Advance exactly to the frozen window; a self-journal request must appear.
	deadline := st.IdleWindowS
	ticks := int(deadline/0.5) + 2
	sawSelf := false
	for i := 1; i < ticks; i++ {
		var emitted []core.Event
		var reqs []core.EffectRequested
		st, emitted, reqs = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i) * 500, Dt: int64(500e6)}})
		if len(emitted) > 0 {
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
		for _, r := range reqs {
			if r.KindName == "self" {
				sawSelf = true
			}
		}
	}
	if !sawSelf {
		t.Fatalf("predicted self-journal at window %.1fs but none fired within %d ticks", deadline, ticks)
	}
}
