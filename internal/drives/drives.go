// Package drives implements the pure continuous physiology: two homeostatic
// drives (energy, curiosity) as plain float64 deficits in [0,1]. It imports no
// core types (see purity gate) and does no I/O, so it is deterministic and
// trivially testable.
package drives

import "math"

// Step advances one awake tick.
//
//	energy += energyRate * dtSec * scale
//	curiosity += curiosityRate * dtSec * scale
//
// both clamped to [0,1].
func StepAwake(energy, curiosity, dtSec, energyRate, curiosityRate, scale float64) (float64, float64) {
	return clamp01(energy + energyRate*dtSec*scale), clamp01(curiosity + curiosityRate*dtSec*scale)
}

// RestoreAsleep lowers energy by asleepRestorePerSec while asleep, clamped to [0,1].
func RestoreAsleep(energy, dtSec, restorePerSec, scale float64) float64 {
	return clamp01(energy - restorePerSec*dtSec*scale)
}

// DecayCuriosity applies the idle decay ("no novel item for a while") at a per-minute rate.
// It is currently unused by the reducer (rise-and-satisfy model only); retained as
// a pure helper in case decay is reintroduced.
func DecayCuriosity(curiosity, dtSec, perMin float64) float64 {
	return clamp01(curiosity - perMin*(dtSec/60.0))
}

// SatisfyCuriosity drops the deficit by amount on a novel item.
func SatisfyCuriosity(curiosity, amount float64) float64 {
	return clamp01(curiosity - amount)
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
