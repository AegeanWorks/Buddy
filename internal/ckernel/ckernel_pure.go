//go:build !cgo

// Package ckernel pure-Go parity backend used when CGO_ENABLED=0. Formulas
// mirror kernel.c and the original drives/attention helpers exactly.
package ckernel

// Backend reports the compiled backend ("cgo" or "pure").
func Backend() string { return "pure" }

func Clamp01(v float64) float64 { return refClamp01(v) }

func StepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale float64) (float64, float64) {
	return refStepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale)
}

func RestoreAsleep(energy, dtSec, restorePerSec, scale float64) float64 {
	return refRestoreAsleep(energy, dtSec, restorePerSec, scale)
}

func DecayCuriosity(curiosity, dtSec, perMin float64) float64 {
	return refDecayCuriosity(curiosity, dtSec, perMin)
}

func SatisfyCuriosity(curiosity, amount float64) float64 {
	return refSatisfyCuriosity(curiosity, amount)
}

func Salience(wMismatch, mismatch, wNovelty, novelty float64) float64 {
	return refSalience(wMismatch, mismatch, wNovelty, novelty)
}

func Mismatch(energy, energySetpoint, curiosity, curiositySetpoint float64) float64 {
	return refMismatch(energy, energySetpoint, curiosity, curiositySetpoint)
}

func Seenness(ageSeconds, halfLife float64) float64 {
	return refSeenness(ageSeconds, halfLife)
}

func Novelty(seenness float64) float64 {
	return refNovelty(seenness)
}
