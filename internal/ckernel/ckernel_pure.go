//go:build !cgo

// Package ckernel pure-Go parity backend used when CGO_ENABLED=0. Formulas
// mirror kernel.c and the original drives/attention helpers exactly.
package ckernel

import "math"

// Backend reports the compiled backend ("cgo" or "pure").
func Backend() string { return "pure" }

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

func Clamp01(v float64) float64 { return clamp01(v) }

func StepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale float64) (float64, float64) {
	return clamp01(energy + energyRate*dtSec*scale), clamp01(curiosity + curiosityRate*dtSec*scale)
}

func RestoreAsleep(energy, dtSec, restorePerSec, scale float64) float64 {
	return clamp01(energy - restorePerSec*dtSec*scale)
}

func DecayCuriosity(curiosity, dtSec, perMin float64) float64 {
	return clamp01(curiosity - perMin*(dtSec/60.0))
}

func SatisfyCuriosity(curiosity, amount float64) float64 {
	return clamp01(curiosity - amount)
}

func Salience(wMismatch, mismatch, wNovelty, novelty float64) float64 {
	return clamp01(wMismatch*mismatch + wNovelty*novelty)
}

func Mismatch(energy, energySetpoint, curiosity, curiositySetpoint float64) float64 {
	m := (math.Abs(energy-energySetpoint) + math.Abs(curiosity-curiositySetpoint)) / 2.0
	return clamp01(m)
}

func Seenness(ageSeconds, halfLife float64) float64 {
	if ageSeconds <= 0 {
		return 1
	}
	if math.IsNaN(halfLife) || halfLife <= 0 {
		return 0 // invalid half-life: treat as fully unseen, never +Inf/NaN
	}
	return math.Exp(-ageSeconds / halfLife)
}

func Novelty(seenness float64) float64 {
	return clamp01(1 - seenness)
}
