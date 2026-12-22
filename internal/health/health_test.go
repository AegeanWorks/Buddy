package health_test

import (
	"math"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/health"
	"buddy/internal/shell/store"
)

func rec(seq uint64, e core.Event) store.Sequenced {
	return store.Sequenced{Seq: seq, Kind: e.Kind(), Event: e}
}

func TestAsleepIsAsleep(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeAsleep
	r := health.Assess(cfg, []store.Sequenced{rec(1, core.Tick{Ts: 1000})}, st, 1000)
	if r.Verdict != health.ASLEEP {
		t.Fatalf("expected ASLEEP, got %s", r.Verdict)
	}
}

func TestHaltedIsHalted(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeHalt
	r := health.Assess(cfg, nil, st, 1000)
	if r.Verdict != health.HALTED {
		t.Fatalf("expected HALTED, got %s", r.Verdict)
	}
}

func TestRecentJournalIsAlive(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectDone{ID: "e", OK: true}),
		rec(3, core.Tick{Ts: 2000}),
	}
	// now only 10s after the last meaningful tick (2s)
	r := health.Assess(cfg, recs, st, 12_000)
	if r.Verdict != health.ALIVE {
		t.Fatalf("expected ALIVE, got %s (%s) age=%.1f", r.Verdict, r.Reason, r.LastActionAgeS)
	}
	if r.Meaningful != 1 {
		t.Fatalf("expected 1 meaningful, got %d", r.Meaningful)
	}
}

func TestLongSilenceIsZombie(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	// last meaningful at tick ts=1000 (1s); now hours later
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectDone{ID: "e", OK: true}),
	}
	now := int64(1000 + 10_000_000) // +10,000s
	r := health.Assess(cfg, recs, st, now)
	if r.Verdict != health.ZOMBIE {
		t.Fatalf("expected ZOMBIE, got %s (%s) age=%.1f", r.Verdict, r.Reason, r.LastActionAgeS)
	}
}

func TestNoActionsMidwayIsStale(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	// 1.5 idle windows elapsed, no action yet
	st.IdleSeconds = float64(cfg.IdleAfterMaxS) * 1.5
	r := health.Assess(cfg, nil, st, 1000)
	if r.Verdict != health.STALE {
		t.Fatalf("expected STALE, got %s (%s)", r.Verdict, r.Reason)
	}
}

// Slept counts as meaningful; a failed EffectDone does not; Wake is a mode
// record, not a meaningful action (plan §6b: journals + sleep transitions).
func TestSleptMeaningfulFailedEffectNot(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	r := health.Assess(cfg, []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.Slept{Energy: 0.9}),
	}, st, 2000)
	if r.Meaningful != 1 {
		t.Fatalf("Slept should be meaningful: got %d", r.Meaningful)
	}
	r = health.Assess(cfg, []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectDone{ID: "e", OK: false, Reason: "disk"}),
	}, st, 2000)
	if r.Meaningful != 0 {
		t.Fatalf("failed EffectDone must not count as meaningful: got %d", r.Meaningful)
	}
	r = health.Assess(cfg, []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.Wake{Cause: core.CauseScheduled}),
	}, st, 2000)
	if r.Meaningful != 0 {
		t.Fatalf("Wake is not a meaningful action per plan §6b: got %d", r.Meaningful)
	}
}

// A future tick timestamp (forward wall-clock jump) must not read as fresh.
func TestFutureTickIsStaleNotAlive(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	r := health.Assess(cfg, []store.Sequenced{rec(1, core.Tick{Ts: 1_000_000})}, st, 1000)
	if r.Verdict != health.STALE {
		t.Fatalf("expected STALE for future tick, got %s (%s)", r.Verdict, r.Reason)
	}
	// Exact boundary: tick == now is NOT a future jump (must not be STALE).
	st.Mode = core.ModeAwake
	r = health.Assess(cfg, []store.Sequenced{rec(1, core.Tick{Ts: 5000})}, st, 5000)
	if r.Verdict == health.STALE {
		t.Fatalf("tick == now must not be STALE: %s", r.Reason)
	}
	// Same boundary in the asleep branch.
	st.Mode = core.ModeAsleep
	r = health.Assess(cfg, []store.Sequenced{rec(1, core.Tick{Ts: 5000})}, st, 5000)
	if r.Verdict != health.ASLEEP {
		t.Fatalf("asleep tick == now should be ASLEEP, got %s (%s)", r.Verdict, r.Reason)
	}
}

// A process that dies while asleep must read ZOMBIE once wall silence passes
// the wake ETA, not ASLEEP forever.
func TestStoppedAsleepBecomesZombie(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeAsleep
	recs := []store.Sequenced{rec(1, core.Tick{Ts: 1000})}
	now := int64(1000 + 60*60*1000) // an hour of wall silence
	r := health.Assess(cfg, recs, st, now)
	if r.Verdict != health.ZOMBIE {
		t.Fatalf("expected ZOMBIE for stopped sleeper, got %s (%s)", r.Verdict, r.Reason)
	}
}

// Wall-clock silence since the last tick overrides a frozen folded IdleSeconds
// (a killed process stops advancing its counters).
func TestWallSilenceOverridesFrozenIdle(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.IdleSeconds = 1
	recs := []store.Sequenced{rec(1, core.Tick{Ts: 1000})}
	now := int64(1000 + int64(3*cfg.IdleAfterMaxS)*1000)
	r := health.Assess(cfg, recs, st, now)
	if r.Verdict != health.ZOMBIE {
		t.Fatalf("expected ZOMBIE from wall silence, got %s (%s)", r.Verdict, r.Reason)
	}
}

func TestWakeResetsAwakeAgeAfterLongSleep(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.Slept{Energy: 0.9}),
		rec(3, core.Tick{Ts: 500_000}),
		rec(4, core.Wake{Cause: core.CauseScheduled}),
	}
	r := health.Assess(cfg, recs, st, 501_000)
	if r.Verdict != health.ALIVE || r.LastActionAgeS > 2 {
		t.Fatalf("fresh wake after long sleep should be ALIVE, got %s age=%.1f (%s)", r.Verdict, r.LastActionAgeS, r.Reason)
	}
}

func TestNonFiniteIdleWindowFallsBackToConfig(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.IdleWindowS = math.NaN()
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectDone{ID: "e", OK: true}),
	}
	now := int64(1000 + int64(3*cfg.IdleAfterMaxS)*1000)
	r := health.Assess(cfg, recs, st, now)
	if r.Verdict != health.ZOMBIE {
		t.Fatalf("NaN idle window must fall back to config and read ZOMBIE, got %s (%s)", r.Verdict, r.Reason)
	}
}

func TestDeadIsSealedNotHalted(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeHalt
	st.Dead = true
	r := health.Assess(cfg, nil, st, 1000)
	if r.Verdict != health.DEAD {
		t.Fatalf("expected DEAD, got %s (%s)", r.Verdict, r.Reason)
	}
}

// Boundary: a tick exactly 1s in the future is tolerated; 1.001s is STALE.
func TestUndatedMeaningfulIsNotFreshForever(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	recs := []store.Sequenced{rec(1, core.EffectDone{ID: "e", OK: true})}
	r := health.Assess(cfg, recs, st, 1000)
	if r.Verdict == health.ALIVE {
		t.Fatalf("undated meaningful action must not read as fresh ALIVE: %s", r.Reason)
	}
	if r.Verdict != health.STALE {
		t.Fatalf("expected STALE for undated meaningful action, got %s (%s)", r.Verdict, r.Reason)
	}
}

func TestAsleepUnknownETABecomesZombie(t *testing.T) {
	cfg := config.Default()
	cfg.AsleepRestorePerSec = 0 // PredictNext yields the 1e9 unknown sentinel
	st := core.NewState()
	st.Mode = core.ModeAsleep
	st.Energy.Deficit = 0.9
	recs := []store.Sequenced{rec(1, core.Tick{Ts: 1000})}
	now := int64(1000 + 60*60*1000) // an hour of silence
	r := health.Assess(cfg, recs, st, now)
	if r.Verdict != health.ZOMBIE {
		t.Fatalf("expected ZOMBIE with unknown wake ETA, got %s (%s)", r.Verdict, r.Reason)
	}
}

func TestHumanDurationGuardsNaNInf(t *testing.T) {
	if got := health.HumanDuration(math.NaN()); got != "now" {
		t.Fatalf("NaN duration = %q", got)
	}
	if got := health.HumanDuration(math.Inf(1)); got != "unknown" {
		t.Fatalf("+Inf duration = %q", got)
	}
	if got := health.HumanDuration(math.Inf(-1)); got != "now" {
		t.Fatalf("-Inf duration = %q", got)
	}
	if got := health.HumanDuration(90); got != "1m30s" {
		t.Fatalf("90s duration = %q", got)
	}
	if got := health.HumanDuration(1.9); got != "2s" {
		t.Fatalf("fractional 1.9s duration = %q, want 2s", got)
	}
}

func TestAssessSanitizesNonFiniteNextExpected(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeAsleep
	st.Energy.Deficit = math.NaN()
	recs := []store.Sequenced{rec(1, core.Tick{Ts: 1000})}
	r := health.Assess(cfg, recs, st, 1000)
	if math.IsNaN(r.NextExpectedS) || math.IsInf(r.NextExpectedS, 0) || r.NextExpectedS < 0 {
		t.Fatalf("NextExpectedS must be finite non-negative, got %v", r.NextExpectedS)
	}
}

func TestAssessTreatsEpochZeroTickAsPresent(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 0}),
		rec(2, core.EffectDone{ID: "e", OK: true}),
	}
	r := health.Assess(cfg, recs, st, 1000)
	if r.Verdict != health.ALIVE || r.LastActionAgeS != 1 {
		t.Fatalf("epoch-zero tick must date the action, got verdict=%s reason=%q age=%.1f", r.Verdict, r.Reason, r.LastActionAgeS)
	}
}

func TestAsleepWithoutTickIsStale(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeAsleep
	r := health.Assess(cfg, nil, st, 1000)
	if r.Verdict == health.ASLEEP {
		t.Fatalf("asleep with no tick timestamp must not read ASLEEP: %s", r.Reason)
	}
}

func TestFutureTickSkewBoundary(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	recs := []store.Sequenced{rec(1, core.Tick{Ts: 6000})}
	if r := health.Assess(cfg, recs, st, 5000); r.Verdict == health.STALE {
		t.Fatalf("1s future tick must not be STALE: %s", r.Reason)
	}
	if r := health.Assess(cfg, recs, st, 4999); r.Verdict != health.STALE {
		t.Fatalf("1.001s future tick must be STALE, got %s (%s)", r.Verdict, r.Reason)
	}
	st.Mode = core.ModeAsleep
	if r := health.Assess(cfg, recs, st, 5000); r.Verdict != health.ASLEEP {
		t.Fatalf("asleep within skew tolerance should be ASLEEP, got %s (%s)", r.Verdict, r.Reason)
	}
	if r := health.Assess(cfg, recs, st, 4999); r.Verdict != health.STALE {
		t.Fatalf("asleep past skew tolerance must be STALE, got %s (%s)", r.Verdict, r.Reason)
	}
}
