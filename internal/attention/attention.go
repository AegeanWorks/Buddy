// Package attention scores perceptions and keeps novelty formulas. Pure; imports
// no core types. Novelty is honest only with memory, so a bounded first-seen map
// is the caller's (core's) responsibility — this package supplies the formulas.
package attention

import "math"

// Salience = wMismatch*mismatch + wNovelty*novelty, clamped to [0,1] so a
// misconfigured weight or negative input cannot exceed the notice scale.
func Salience(wMismatch, mismatch, wNovelty, novelty float64) float64 {
	return clamp01(wMismatch*mismatch + wNovelty*novelty)
}

// Mismatch = mean absolute deviation of each deficit from its rest setpoint.
func Mismatch(energy, energySetpoint, curiosity, curiositySetpoint float64) float64 {
	m := (math.Abs(energy-energySetpoint) + math.Abs(curiosity-curiositySetpoint)) / 2.0
	return clamp01(m)
}

// Seenness = exp(-ageSeconds / halfLife). An unseen hash is handled by the
// caller (seenness 0); here ageSeconds is always a real age.
func Seenness(ageSeconds, halfLife float64) float64 {
	if ageSeconds <= 0 {
		return 1
	}
	return math.Exp(-ageSeconds / halfLife)
}

// Novelty = 1 - seenness, clamped [0,1].
func Novelty(seenness float64) float64 {
	return clamp01(1 - seenness)
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
