// Package attention scores perceptions and keeps novelty formulas. Pure; imports
// no core types. Novelty is honest only with memory, so a bounded first-seen map
// is the caller's (core's) responsibility — this package supplies the formulas.
package attention

import "buddy/internal/ckernel"

// Salience = wMismatch*mismatch + wNovelty*novelty, clamped to [0,1] so a
// misconfigured weight or negative input cannot exceed the notice scale.
// Callers that encode the boredom gate must pass novelty already scaled by the
// curiosity deficit (reduce.go passes novelty*curiosity.Deficit); this helper
// applies no extra scaling.
func Salience(wMismatch, mismatch, wNovelty, novelty float64) float64 {
	return ckernel.Salience(wMismatch, mismatch, wNovelty, novelty)
}

// Mismatch = mean absolute deviation of each deficit from its rest setpoint.
func Mismatch(energy, energySetpoint, curiosity, curiositySetpoint float64) float64 {
	return ckernel.Mismatch(energy, energySetpoint, curiosity, curiositySetpoint)
}

// Seenness = exp(-ageSeconds / halfLife). An unseen hash is handled by the
// caller (seenness 0); here ageSeconds is always a real age. ageSeconds <= 0
// yields 1 (fully seen) regardless of halfLife; a non-positive or NaN halfLife
// at positive age yields 0 (fully unseen) rather than +Inf/NaN.
func Seenness(ageSeconds, halfLife float64) float64 {
	return ckernel.Seenness(ageSeconds, halfLife)
}

// Novelty = 1 - seenness, clamped [0,1].
func Novelty(seenness float64) float64 {
	return ckernel.Novelty(seenness)
}
