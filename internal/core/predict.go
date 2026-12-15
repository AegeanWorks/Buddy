package core

import "buddy/internal/config"

// Prediction is what the organism expects to do next, computed deterministically
// from its own state and config — no language model, just introspection over its
// own parameters and the cascade it actually runs.
type Prediction struct {
	Action     Action
	ETASeconds float64
	Reason     string
}

// PredictNext returns Buddy's own forecast of its next meaningful action. It is
// the same cascade the reducer executes, evaluated forward instead of applied.
func PredictNext(cfg config.Config, s State) Prediction {
	scale := cfg.TimeScale
	switch s.Mode {
	case ModeHalt:
		return Prediction{ActionIdle, 0, "halted; waiting for resume"}
	case ModeAsleep:
		rate := cfg.AsleepRestorePerSec * scale
		if rate <= 0 {
			return Prediction{ActionSleep, 1e9, "asleep; no restore rate"}
		}
		eta := (s.Energy.Deficit - cfg.WakeThreshold) / rate
		if eta < 0 {
			eta = 0
		}
		return Prediction{ActionSleep, eta, "asleep; waking when rested"}
	}

	if s.PendingNotice != "" {
		return Prediction{ActionNoticed, 0, "a novel salient item is pending"}
	}

	energyRate := cfg.EnergyRate * scale
	timeToSleep := 1e9
	if energyRate > 0 {
		timeToSleep = (cfg.EnergySleepAt - s.Energy.Deficit) / energyRate
		if timeToSleep < 0 {
			timeToSleep = 0
		}
	}

	window := s.IdleWindowS
	if window == 0 {
		window = idleAfterSeconds(s.OrganismID, s.TickCount, cfg.IdleAfterMinS, cfg.IdleAfterMaxS)
	}
	elapsed := s.IdleSeconds
	timeToSelf := window - elapsed
	if timeToSelf < 0 {
		timeToSelf = 0
	}

	if timeToSleep <= timeToSelf {
		return Prediction{ActionSleep, timeToSleep, "tiring before the idle window"}
	}
	return Prediction{ActionSelf, timeToSelf, "idle window elapsing"}
}
