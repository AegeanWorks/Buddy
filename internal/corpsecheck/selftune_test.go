package corpsecheck_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/corpsecheck"
)

// The self-improvement claim, measured: in a high-stimulus "flood" environment
// the organism's tempo drifts out of the healthy band with a frozen threshold,
// and its self-tuning (raising notice_thr) brings it back into band. This is
// "improvement" defined by the plan's own liveness criterion.
func TestSelfTuningKeepsTempoInFlood(t *testing.T) {
	const ticks = 20000
	const hours = float64(ticks) * 0.5 / 3600.0

	cfg := config.Default() // tuning active

	adaptive := corpsecheck.Evaluate(corpsecheck.SimulateSeeded(cfg, corpsecheck.ArmLive, ticks, 10, "seed"), hours)
	t.Logf("adaptive flood: per_h=%.1f pass=%v %v", adaptive.JournalPerHour, adaptive.Pass, adaptive.Reasons)
	if !adaptive.Pass {
		t.Fatalf("self-tuning should bring flood tempo into band, got %v", adaptive.Reasons)
	}

	static := cfg
	static.TuneWindowS = 0 // tuning disabled: frozen threshold
	frozen := corpsecheck.Evaluate(corpsecheck.SimulateSeeded(static, corpsecheck.ArmLive, ticks, 10, "seed"), hours)
	t.Logf("frozen   flood: per_h=%.1f pass=%v %v", frozen.JournalPerHour, frozen.Pass, frozen.Reasons)
	if frozen.Pass {
		t.Fatalf("expected the frozen config to fail in flood so adaptation is demonstrably doing the work (per_h=%.1f)", frozen.JournalPerHour)
	}
	if adaptive.JournalPerHour >= frozen.JournalPerHour {
		t.Fatalf("expected tuning to lower tempo: adaptive=%.1f frozen=%.1f", adaptive.JournalPerHour, frozen.JournalPerHour)
	}
}
