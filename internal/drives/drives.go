// Package drives implements the pure continuous physiology: two homeostatic
// drives (energy, curiosity) as plain float64 deficits in [0,1]. It imports no
// core types (see purity gate) and does no I/O, so it is deterministic and
// trivially testable.
package drives

import "buddy/internal/ckernel"

// Step advances one awake tick.
//
//	energy += energyRate * dtSec * scale
//	curiosity += curiosityRate * dtSec * scale
//
// both clamped to [0,1]. The scalar math runs through the Tier-C ckernel (C
// with cgo; pure-Go parity fallback when CGO_ENABLED=0).
func StepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale float64) (float64, float64) {
	return ckernel.StepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale)
}

// RestoreAsleep lowers energy by asleepRestorePerSec while asleep, clamped to [0,1].
func RestoreAsleep(energy, dtSec, restorePerSec, scale float64) float64 {
	return ckernel.RestoreAsleep(energy, dtSec, restorePerSec, scale)
}

// DecayCuriosity applies the idle decay ("no novel item for a while") at a per-minute rate.
// It is currently unused by the reducer (rise-and-satisfy model only); retained as
// a pure helper in case decay is reintroduced.
func DecayCuriosity(curiosity, dtSec, perMin float64) float64 {
	return ckernel.DecayCuriosity(curiosity, dtSec, perMin)
}

// SatisfyCuriosity drops the deficit by amount on a novel item.
func SatisfyCuriosity(curiosity, amount float64) float64 {
	return ckernel.SatisfyCuriosity(curiosity, amount)
}
