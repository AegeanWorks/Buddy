package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

// The max-sleep watchdog guarantees the organism can never sleep forever, even
// if the energy restore rate is misconfigured to zero. Without it, "awake when
// rested" is only a promise the drives keep.
func TestMaxSleepWatchdogWakes(t *testing.T) {
	cfg := config.Default()
	cfg.AsleepRestorePerSec = 0 // broken restore: energy never falls
	cfg.MaxSleepS = 10          // 10 sim-seconds watchdog
	cfg.TimeScale = 1

	st := core.NewState()
	st.OrganismID = "wd"
	st.Energy.Deficit = 0.79 // one big tick tips it into sleep

	// Enter sleep.
	var emitted []core.Event
	st, emitted, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(60 * 1e9)}})
	if st.Mode != core.ModeAsleep {
		t.Fatalf("expected asleep after energy threshold, got mode=%d", st.Mode)
	}
	st, _, _ = core.Reduce(cfg, st, emitted)

	// With no restore, it would sleep forever; the watchdog must wake it.
	for i := 0; i < 20 && st.Mode == core.ModeAsleep; i++ {
		st, emitted, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i+2) * 1000, Dt: int64(1e9)}})
		if len(emitted) > 0 {
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
	}
	if st.Mode != core.ModeAwake {
		t.Fatalf("watchdog did not wake the organism: mode=%d asleepSeconds=%.1f", st.Mode, st.AsleepSeconds)
	}
}
