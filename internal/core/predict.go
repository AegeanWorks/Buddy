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
	if s.Dead {
		// A sealed organism has no next action and no wake ETA (1e9 = unknown).
		return Prediction{ActionIdle, 1e9, "sealed; life ended"}
	}
	switch s.Mode {
	case ModeHalt:
		return Prediction{ActionIdle, 1e9, "halted; waiting for resume"}
	case ModeAsleep:
		eta := 1e9
		if rate := cfg.AsleepRestorePerSec * scale; rate > 0 {
			eta = (s.Energy.Deficit - cfg.WakeThreshold) / rate
			if eta < 0 {
				eta = 0
			}
		}
		// The watchdog can wake it earlier than a full restore.
		if remaining := float64(cfg.MaxSleepS) - s.AsleepSeconds; remaining < eta {
			if remaining < 0 {
				remaining = 0
			}
			eta = remaining
		}
		return Prediction{ActionSleep, eta, "asleep; waking when rested"}
	}

	// The body acts before deliberation: the reducer sleeps whenever energy is
	// STRICTLY over the threshold, even when the accumulation rate is zero.
	if s.Energy.Deficit > cfg.EnergySleepAt {
		return Prediction{ActionSleep, 0, "tired now; sleep preempts"}
	}
	energyRate := cfg.EnergyRate * scale
	timeToSleep := 1e9
	if energyRate > 0 {
		timeToSleep = (cfg.EnergySleepAt - s.Energy.Deficit) / energyRate
		if timeToSleep < 0 {
			timeToSleep = 0
		}
	}
	if timeToSleep <= 0 {
		return Prediction{ActionSleep, 0, "tired now; sleep preempts"}
	}
	if s.ActiveEffectID != "" {
		return Prediction{ActionIdle, 1e9, "async effect in flight blocks deliberation"}
	}

	if s.PendingNotice != "" {
		return Prediction{ActionNoticed, 0, "a novel salient item is pending"}
	}

	window := s.IdleWindowS
	if window == 0 {
		// The reducer freezes the window at the NEXT Tick (after TickCount++); use
		// the same tick number here so forecast and behavior agree exactly.
		window = idleAfterSeconds(s.OrganismID, s.TickCount+1, cfg.IdleAfterMinS, cfg.IdleAfterMaxS)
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
