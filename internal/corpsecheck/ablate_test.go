package corpsecheck_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/corpsecheck"
)

// Drive causality: perturbing each live drive's rate by ±10% must change the
// organism's action mix beyond noise — a drive whose perturbation changes nothing
// is decorative. This is the check the plan calls "exact-ablation" (>0.02).
//
// Run at a stimulus cadence where both drives operate: at very sparse cadence
// curiosity saturates between items and cannot gate noticing.
func TestDriveAblationNonDecorative(t *testing.T) {
	cfg := config.Default()
	res := corpsecheck.Ablate(cfg, 20000, 60, "ablate-seed")
	for name, a := range res {
		t.Logf("%-10s mixDelta=%.3f (up=%.3f down=%.3f) tickDelta=%.4f",
			name, a.MixDelta, a.Up, a.Down, a.TickDelta)
		if a.Decorative() {
			t.Errorf("drive %q is decorative: mixDelta=%.3f <= 0.02", name, a.MixDelta)
		}
		// Dose-response: both directions must move, not one lucky perturbation.
		if a.Up <= 0.02 || a.Down <= 0.02 {
			t.Errorf("drive %q lacks dose-response: up=%.3f down=%.3f", name, a.Up, a.Down)
		}
	}
}

// A deliberately dead drive must be caught: if a drive has no effect on decisions
// the ablation must report it as decorative. We simulate that by making the
// salience weight for novelty zero AND checking the curiosity drive no longer
// steers noticing — the ablation's own negative control.
func TestAblationHasTeeth(t *testing.T) {
	cfg := config.Default()
	// With novelty weight 0, noticing no longer depends on curiosity at all.
	cfg.WNovelty = 0
	cfg.NoticeThr = 2.0 // unreachable: nothing is ever noticed
	res := corpsecheck.Ablate(cfg, 20000, 60, "ablate-seed")
	if !res["curiosity"].Decorative() {
		t.Errorf("with noticing disabled, curiosity should be decorative; got mixDelta=%.3f", res["curiosity"].MixDelta)
	}
}
