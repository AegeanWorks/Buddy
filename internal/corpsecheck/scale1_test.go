package corpsecheck_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/corpsecheck"
)

// Scale-1 smoke: the "realistic" profile (time_scale=1) must still complete two
// full sleep→wake cycles within the expected band, and still read ALIVE. At
// scale 1 the cycle is ~19 min: awake from the 0.2 wake threshold to the 0.8
// sleep threshold = 0.6·1800s = 1080s, plus restore 0.6/(1/60) = 36s.
// So 8000 ticks of 0.5s = 66.7 min covers ≥3 cycles.
func TestScale1TwoCycles(t *testing.T) {
	cfg := config.Default()
	cfg.TimeScale = 1
	const ticks = 8000
	const tickMs = 500

	samples := corpsecheck.SimulateSeeded(cfg, corpsecheck.ArmLive, ticks, 900, "scale1")

	var sleepTimes []int64
	var modes []core.Mode
	for _, s := range samples {
		modes = append(modes, s.Mode)
		if s.Action == core.ActionSleep {
			sleepTimes = append(sleepTimes, s.TsMs)
		}
	}

	// Two full cycles: at least two sleeps and two wakes (Awake→Asleep→Awake→...→Awake).
	sleeps, wakes := 0, 0
	for i := 1; i < len(modes); i++ {
		if modes[i] == core.ModeAsleep && modes[i-1] == core.ModeAwake {
			sleeps++
		}
		if modes[i] == core.ModeAwake && modes[i-1] == core.ModeAsleep {
			wakes++
		}
	}
	if sleeps < 2 || wakes < 2 {
		t.Fatalf("expected >=2 full sleep/wake cycles at scale 1, got sleeps=%d wakes=%d", sleeps, wakes)
	}

	// Expected band: a scale-1 cycle is ~1116s (18.6 min); allow 15..25 min.
	for i := 1; i < len(sleepTimes); i++ {
		gapS := float64(sleepTimes[i]-sleepTimes[i-1]) / 1000.0
		t.Logf("scale-1 cycle gap: %.0fs (%.1f min)", gapS, gapS/60)
		if gapS < 15*60 || gapS > 25*60 {
			t.Errorf("scale-1 cycle gap %.0fs outside 15..25 min band", gapS)
		}
	}

	// The realistic profile must still read ALIVE under the same liveness bands.
	v := corpsecheck.Evaluate(samples, float64(ticks)*tickMs/1000.0/3600.0)
	t.Logf("scale1: actions=%d ent=%.2f distinct=%d per_h=%.1f pass=%v %v",
		v.ActionCount, v.Entropy, v.DistinctActions, v.JournalPerHour, v.Pass, v.Reasons)
	if !v.Pass {
		t.Fatalf("scale-1 run should read ALIVE, got %v", v.Reasons)
	}
}
