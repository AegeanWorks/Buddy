package corpsecheck_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/corpsecheck"
)

func TestSimulateNegativeTicksDoesNotPanic(t *testing.T) {
	if got := corpsecheck.SimulateSeeded(config.Default(), corpsecheck.ArmLive, -1, 0, "s"); len(got) != 0 {
		t.Fatalf("negative ticks must produce an empty trace, got %d samples", len(got))
	}
}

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

func TestNoIntervalCVMetronomeGateWithoutPositiveGaps(t *testing.T) {
	samples := []corpsecheck.Sample{
		{Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: 0},
		{Action: core.ActionSleep, Mode: core.ModeAwake, TsMs: 10_000},
		{Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: 10_000},
		{Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: 10_000},
	}
	v := corpsecheck.Evaluate(samples, 1.0)
	if strings.Contains(strings.Join(v.Reasons, "; "), "metronome signature") {
		t.Fatalf("insufficient positive gaps must not trip metronome gate: %+v", v)
	}
}

func TestClockworkMetronomeDilutedBySleepRejected(t *testing.T) {
	var samples []corpsecheck.Sample
	ts := int64(0)
	for i := 0; i < 100; i++ {
		action := core.ActionSelf
		mode := core.ModeAwake
		if i%2 == 1 {
			action = core.ActionNoticed
		}
		if i%10 == 9 {
			action = core.ActionSleep
			mode = core.ModeAsleep
		}
		if i > 0 && samples[i-1].Action == core.ActionSleep {
			ts += 600_000
		}
		samples = append(samples, corpsecheck.Sample{Action: action, Mode: mode, TsMs: ts})
		ts += 60_000
	}
	v := corpsecheck.Evaluate(samples, float64(ts)/3_600_000.0)
	if v.Pass || !strings.Contains(strings.Join(v.Reasons, "; "), "metronome signature") {
		t.Fatalf("sleep-diluted clockwork rhythm should fail the CV gate: %+v", v)
	}
}

// A two-type timer with small jitter clears diversity/entropy/rate but its
// near-regular gaps must still fail the interval-CV gate.
func TestSmallJitterMetronomeRejected(t *testing.T) {
	samples := make([]corpsecheck.Sample, 0, 20)
	ts := int64(0)
	jitter := []int64{170_000, 190_000, 180_000}
	for i := 0; i < 20; i++ {
		act := core.ActionSelf
		if i%2 == 1 {
			act = core.ActionSleep
		}
		if i > 0 {
			ts += jitter[(i-1)%len(jitter)]
		}
		samples = append(samples, corpsecheck.Sample{Action: act, Mode: core.ModeAwake, TsMs: ts})
	}
	v := corpsecheck.Evaluate(samples, 1.0)
	if v.Pass {
		t.Fatalf("small-jitter timer metronome must fail; verdict=%+v", v)
	}
	if !strings.Contains(strings.Join(v.Reasons, "; "), "metronome signature") {
		t.Fatalf("expected metronome reason, got %v", v.Reasons)
	}
}
