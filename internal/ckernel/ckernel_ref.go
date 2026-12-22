package ckernel

import "math"

// Reference pure-Go formulas, always compiled so tests can compare them
// against the active backend (C when cgo is enabled, pure Go otherwise).

func refClamp01(v float64) float64 {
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

func refStepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale float64) (float64, float64) {
	return refClamp01(energy + energyRate*dtSec*scale), refClamp01(curiosity + curiosityRate*dtSec*scale)
}

func refRestoreAsleep(energy, dtSec, restorePerSec, scale float64) float64 {
	return refClamp01(energy - restorePerSec*dtSec*scale)
}

func refDecayCuriosity(curiosity, dtSec, perMin float64) float64 {
	return refClamp01(curiosity - perMin*(dtSec/60.0))
}

func refSatisfyCuriosity(curiosity, amount float64) float64 {
	return refClamp01(curiosity - amount)
}

func refSalience(wMismatch, mismatch, wNovelty, novelty float64) float64 {
	return refClamp01(wMismatch*mismatch + wNovelty*novelty)
}

func refMismatch(energy, energySetpoint, curiosity, curiositySetpoint float64) float64 {
	m := (math.Abs(energy-energySetpoint) + math.Abs(curiosity-curiositySetpoint)) / 2.0
	return refClamp01(m)
}

func refSeenness(ageSeconds, halfLife float64) float64 {
	if math.IsNaN(ageSeconds) || ageSeconds <= 0 {
		return 1
	}
	if math.IsNaN(halfLife) || halfLife <= 0 {
		return 0
	}
	v := math.Exp(-ageSeconds / halfLife)
	if math.IsNaN(v) {
		return 0
	}
	return v
}

func refNovelty(seenness float64) float64 {
	return refClamp01(1 - seenness)
}
