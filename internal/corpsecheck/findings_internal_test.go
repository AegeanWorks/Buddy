package corpsecheck

import (
	"testing"

	"buddy/internal/core"
)

func TestMixDistanceEmptyDistributionIsMax(t *testing.T) {
	a := []Sample{{Action: core.ActionNoticed}}
	b := []Sample{{Action: core.ActionIdle}}
	if got := mixDistance(a, b); got != 1 {
		t.Fatalf("meaningful vs empty trace = %v, want 1", got)
	}
	if got := mixDistance(b, b); got != 0 {
		t.Fatalf("both empty traces = %v, want 0", got)
	}
}

func TestMaxAwakeGapTreatsHaltAsBoundary(t *testing.T) {
	samples := []Sample{
		{Action: core.ActionNoticed, Mode: core.ModeAwake, TsMs: 0},
		{Action: core.ActionIdle, Mode: core.ModeHalt, TsMs: 1000},
		{Action: core.ActionIdle, Mode: core.ModeAwake, TsMs: 500_000},
		{Action: core.ActionNoticed, Mode: core.ModeAwake, TsMs: 600_000},
	}
	if got := maxAwakeGapS(samples); got > 300 {
		t.Fatalf("halt span counted as awake gap: %.0fs", got)
	}
}
