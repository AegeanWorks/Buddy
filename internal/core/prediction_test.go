package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

// advance runs n ticks, folding emitted events, and returns the final state plus
// all emitted events seen.
func advance(cfg config.Config, st core.State, n int, dtMs int64) (core.State, []core.Event) {
	var all []core.Event
	for i := 0; i < n; i++ {
		ts := int64(i) * dtMs
		var emitted []core.Event
		st, emitted, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: ts, Dt: dtMs * 1e6}})
		all = append(all, emitted...)
		if len(emitted) > 0 {
			// Fold non-log-only emitted (Wake/ClockJump/EffectRequested); prediction
			// records are log-only and fold to no-ops.
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
	}
	return st, all
}

// Buddy must arm a prediction and resolve it (hit or miss) as it lives.
func TestPredictionIsArmedAndResolved(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "pred"
	st, _ = advance(cfg, st, 1, 500)
	if !st.PredPending {
		t.Fatal("expected a prediction to be armed after a tick while awake")
	}
	// Run long enough to cross at least one meaningful action (sleep or self).
	st, _ = advance(cfg, st, 4000, 500)
	if total := st.PredHits + st.PredMisses; total == 0 {
		t.Fatalf("expected some predictions to be resolved, got 0 (hits+misses)")
	}
}

// A deliberately wrong prediction must count as a miss — the mechanism is not
// rigged to always succeed.
func TestPredictionCanBeWrong(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "pred"
	// Force an impossible prediction: we say we will notice, but no item exists.
	st.PredPending = true
	st.PredAction = core.ActionNoticed
	st.PredDeadlineMs = 1000 // already in the past relative to the ticks below

	before := st.PredMisses
	st, _ = advance(cfg, st, 10, 500)
	if st.PredMisses <= before {
		t.Fatalf("expected the impossible prediction to time out as a miss (misses %d -> %d)", before, st.PredMisses)
	}
}

// Correct prediction is a hit: force the state so the next action is a timeout-free
// matched sleep, and confirm hits increment.
func TestPredictionHitOnMatchingAction(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "pred"
	st.Energy.Deficit = 0.79
	st.PredPending = true
	st.PredAction = core.ActionSleep
	st.PredDeadlineMs = 1_000_000

	before := st.PredHits
	// One big tick pushes energy over the sleep threshold -> ActionSleep.
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(60 * 1e9)}})
	if st.PredHits != before+1 {
		t.Fatalf("expected a hit for the matching sleep prediction (hits %d -> %d)", before, st.PredHits)
	}
	if st.PredMisses != 0 {
		t.Fatalf("expected no miss, got %d", st.PredMisses)
	}
}
