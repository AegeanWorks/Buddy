package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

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
