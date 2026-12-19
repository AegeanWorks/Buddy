package corpsecheck

import (
	"buddy/internal/config"
	"buddy/internal/core"
)

// AblationResult is the effect of perturbing one drive's dynamics.
type AblationResult struct {
	// MixDelta is a total-variation distance between the action mixes (fractions
	// of meaningful actions of each kind) of the baseline and the perturbed run,
	// averaged over the +10% and -10% perturbations. It is the decision-level
	// measure: "did the drive change *what* the organism does?".
	MixDelta float64
	// Up and Down are the MixDelta for +10% and -10% (dose-response: both should
	// exceed the threshold, not one lucky direction).
	Up, Down float64
	// TickDelta is the fraction of ticks whose chosen action differs (+10%), kept
	// for reference. It is tiny even for a causal drive, because meaningful
	// actions are ~1% of ticks — which is why MixDelta gates instead.
	TickDelta float64
}

// Decorative reports whether the drive failed the causal threshold. The gate
// requires BOTH perturbation directions to move the action mix: a mean above the
// threshold with one direction at zero is not a causal dose-response.
func (a AblationResult) Decorative() bool {
	return a.MixDelta <= 0.02 || a.Up <= 0.02 || a.Down <= 0.02
}

// Ablate is the "decorative-drive killer": it replays the SAME deterministic
// simulation with one drive's rate perturbed ±10% and measures how much the
// organism's action mix changes. A drive that steers behaviour is causal; a drive
// whose perturbation changes nothing is decorative by definition.
//
// Run it at a stimulus cadence where both drives operate (see the corpse-check
// gate): a physically satisfying drive that never reaches a decision boundary is
// decorative in that regime, which is a real finding about the parameters.
func Ablate(cfg config.Config, ticks, novelEvery int, seed string) map[string]AblationResult {
	// Freeze self-tuning: ablation measures the direct drive->decision path. If the
	// adaptive controller ran, it would compensate the perturbation (e.g. +10%
	// curiosity raises the tempo, the controller raises the threshold) and damp the
	// measured delta.
	cfg.TuneWindowS = 0
	base := SimulateSeeded(cfg, ArmLive, ticks, novelEvery, seed)

	run := func(mutate func(*config.Config)) (mix, tick float64) {
		alt := cfg
		mutate(&alt)
		pert := SimulateSeeded(alt, ArmLive, ticks, novelEvery, seed)
		mix = mixDistance(base, pert)
		n := len(base)
		if len(pert) < n {
			n = len(pert)
		}
		changed := 0
		for i := 0; i < n; i++ {
			if base[i].Action != pert[i].Action {
				changed++
			}
		}
		if n > 0 {
			tick = float64(changed) / float64(n)
		}
		return mix, tick
	}

	out := map[string]AblationResult{}
	for _, spec := range []struct {
		name string
		up   func(*config.Config)
		down func(*config.Config)
	}{
		{"energy", func(c *config.Config) { c.EnergyRate *= 1.1 }, func(c *config.Config) { c.EnergyRate *= 0.9 }},
		{"curiosity", func(c *config.Config) { c.CuriosityRate *= 1.1 }, func(c *config.Config) { c.CuriosityRate *= 0.9 }},
	} {
		up, tick := run(spec.up)
		down, _ := run(spec.down)
		out[spec.name] = AblationResult{
			MixDelta:  (up + down) / 2,
			Up:        up,
			Down:      down,
			TickDelta: tick,
		}
	}
	return out
}

// mixDistance is the total-variation distance between the meaningful-action
// distributions (idle excluded) of two traces.
func mixDistance(a, b []Sample) float64 {
	ca := map[int]int{}
	cb := map[int]int{}
	totA, totB := 0, 0
	for _, s := range a {
		if isJournal(s.Action) || s.Action == core.ActionSleep {
			ca[int(s.Action)]++
			totA++
		}
	}
	for _, s := range b {
		if isJournal(s.Action) || s.Action == core.ActionSleep {
			cb[int(s.Action)]++
			totB++
		}
	}
	if totA == 0 && totB == 0 {
		return 0
	}
	if totA == 0 || totB == 0 {
		return 1 // one side has meaningful actions, the other has none: max distance
	}
	// Union of action kinds present in either.
	keys := map[int]bool{}
	for k := range ca {
		keys[k] = true
	}
	for k := range cb {
		keys[k] = true
	}
	diff := 0.0
	for k := range keys {
		pa := float64(ca[k]) / float64(totA)
		pb := float64(cb[k]) / float64(totB)
		if d := pa - pb; d < 0 {
			diff += -d
		} else {
			diff += d
		}
	}
	return diff / 2
}
