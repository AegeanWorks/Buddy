package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestPredictActiveEffectBlocksDeliberation(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.PendingNotice = "h"
	st.ActiveEffectID = "e-0123456789abcdef"
	p := core.PredictNext(cfg, st)
	if p.Action != core.ActionIdle || p.ETASeconds < 1e9 {
		t.Fatalf("active in-flight effect must block forecasted deliberation, got %+v", p)
	}
}

// A sealed organism must have no next action and no wake ETA even if the folded
// mode is still Asleep.
func TestPredictSealedHasNoETA(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Dead = true
	st.Mode = core.ModeAsleep
	p := core.PredictNext(cfg, st)
	if p.ETASeconds < 1e9 || p.Action != core.ActionIdle {
		t.Fatalf("sealed prediction must be idle/unknown ETA, got %+v", p)
	}
}
