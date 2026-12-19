//go:build cgo

// Package ckernel is the Tier-C native C kernel for Buddy's pure scalar math
// (drives/attention formulas). With cgo it calls the C implementation in
// kernel.c; with CGO_ENABLED=0 the pure Go parity implementation in
// ckernel_pure.go is built instead. Deterministic, no allocation, no I/O.
package ckernel

/*
#cgo CFLAGS: -I${SRCDIR}
#cgo !windows LDFLAGS: -lm
#include "kernel.h"
*/
import "C"

// Backend reports the compiled backend ("cgo" or "pure").
func Backend() string { return "cgo" }

func Clamp01(v float64) float64 { return float64(C.buddy_clamp01(C.double(v))) }

func StepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale float64) (float64, float64) {
	var oe, oc C.double
	C.buddy_step_awake(C.double(energy), C.double(curiosity), C.double(dtSec),
		C.double(energyRate), C.double(curiosityRate), C.double(scale), &oe, &oc)
	return float64(oe), float64(oc)
}

func RestoreAsleep(energy, dtSec, restorePerSec, scale float64) float64 {
	return float64(C.buddy_restore_asleep(C.double(energy), C.double(dtSec),
		C.double(restorePerSec), C.double(scale)))
}

func DecayCuriosity(curiosity, dtSec, perMin float64) float64 {
	return float64(C.buddy_decay_curiosity(C.double(curiosity), C.double(dtSec), C.double(perMin)))
}

func SatisfyCuriosity(curiosity, amount float64) float64 {
	return float64(C.buddy_satisfy_curiosity(C.double(curiosity), C.double(amount)))
}

func Salience(wMismatch, mismatch, wNovelty, novelty float64) float64 {
	return float64(C.buddy_salience(C.double(wMismatch), C.double(mismatch),
		C.double(wNovelty), C.double(novelty)))
}

func Mismatch(energy, energySetpoint, curiosity, curiositySetpoint float64) float64 {
	return float64(C.buddy_mismatch(C.double(energy), C.double(energySetpoint),
		C.double(curiosity), C.double(curiositySetpoint)))
}

func Seenness(ageSeconds, halfLife float64) float64 {
	return float64(C.buddy_seenness(C.double(ageSeconds), C.double(halfLife)))
}

func Novelty(seenness float64) float64 {
	return float64(C.buddy_novelty(C.double(seenness)))
}
