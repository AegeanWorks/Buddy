package corpsecheck_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/corpsecheck"
)

// The aliveness gate must hold across multiple seeds (organism IDs → different
// deterministic window jitter), so it is not tuned to a single trajectory. This is
// the plan's held-out robustness check: >=4/5 seeds pass.
func TestFiveSeedRobustness(t *testing.T) {
	cfg := config.Default()
	const ticks = 20000
	const hours = float64(ticks) * 0.5 / 3600.0

	seeds := []string{"seed-a", "seed-b", "seed-c", "seed-d", "seed-e"}
	pass := 0
	for _, s := range seeds {
		v := corpsecheck.Evaluate(corpsecheck.SimulateSeeded(cfg, corpsecheck.ArmLive, ticks, 900, s), hours)
		t.Logf("%s: pass=%v ent=%.2f distinct=%d max=%.2f /h=%.1f %v",
			s, v.Pass, v.Entropy, v.DistinctActions, v.MaxActionShare, v.JournalPerHour, v.Reasons)
		if v.Pass {
			pass++
		}
	}
	if pass < 4 {
		t.Fatalf("aliveness gate not robust: only %d/5 seeds passed", pass)
	}
}
