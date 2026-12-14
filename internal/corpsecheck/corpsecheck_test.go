package corpsecheck_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/corpsecheck"
)

// The detector must PASS a live build and FAIL a dead or metronome build.
func TestThreeArmFalsifiability(t *testing.T) {
	cfg := config.Default()
	const ticks = 20000 // ~2.7h at 0.5s
	const hours = float64(ticks) * 0.5 / 3600.0

	live := corpsecheck.Evaluate(corpsecheck.Simulate(cfg, corpsecheck.ArmLive, ticks, 900), hours)
	dead := corpsecheck.Evaluate(corpsecheck.Simulate(cfg, corpsecheck.ArmDead, ticks, 0), hours)
	metro := corpsecheck.Evaluate(corpsecheck.Simulate(cfg, corpsecheck.ArmMetronome, ticks, 0), hours)

	t.Logf("live: pass=%v ent=%.2f distinct=%d max=%.2f /h=%.1f reasons=%v",
		live.Pass, live.Entropy, live.DistinctActions, live.MaxActionShare, live.JournalPerHour, live.Reasons)
	t.Logf("dead: pass=%v reasons=%v", dead.Pass, dead.Reasons)
	t.Logf("metro: pass=%v ent=%.2f distinct=%d /h=%.1f reasons=%v",
		metro.Pass, metro.Entropy, metro.DistinctActions, metro.JournalPerHour, metro.Reasons)

	if !live.Pass {
		t.Errorf("live arm should PASS, got reasons=%v", live.Reasons)
	}
	if dead.Pass {
		t.Errorf("dead arm should FAIL")
	}
	if metro.Pass {
		t.Errorf("metronome arm should FAIL, but passed: ent=%.2f /h=%.1f", metro.Entropy, metro.JournalPerHour)
	}
}
