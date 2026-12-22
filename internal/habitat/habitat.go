// Package habitat is Buddy's minimal pure simulated world: two places, a
// regrowing grove, and a hunger drive satisfied by foraging and eating. It has
// no I/O, wall clock, or core dependency so the reducer stays deterministic and
// replayable.
package habitat

import "math"

type Place uint8

const (
	PlaceDen Place = iota
	PlaceGrove
)

func (p Place) String() string {
	switch p {
	case PlaceDen:
		return "den"
	case PlaceGrove:
		return "grove"
	default:
		return "unknown"
	}
}

type Action uint8

const (
	ActionIdle Action = iota
	ActionMove
	ActionForage
	ActionEat
)

func (a Action) String() string {
	switch a {
	case ActionIdle:
		return "idle"
	case ActionMove:
		return "move"
	case ActionForage:
		return "forage"
	case ActionEat:
		return "eat"
	default:
		return "unknown"
	}
}

const (
	GroveCap        = 2
	CarryCap        = 1
	HungerThreshold = 0.35
	MealRestore     = 0.45
	HungerRatePerS  = 1.0 / 900.0
	GroveRegrowS    = 360.0
	maxSimDt        = 1_000_000.0
)

// State is the folded habitat state. It stays scalar so State.Clone and JSON
// snapshots need no nested collection cloning.
type State struct {
	Place      Place   `json:"place"`
	Hunger     float64 `json:"hunger"`
	Carrying   int     `json:"carrying"`
	GroveYield int     `json:"grove_yield"`
	RegrowS    float64 `json:"regrow_s"`
	Moves      uint64  `json:"moves"`
	Forages    uint64  `json:"forages"`
	Eats       uint64  `json:"eats"`
}

func New() State {
	return State{
		Place:      PlaceDen,
		Hunger:     HungerThreshold,
		GroveYield: GroveCap,
	}
}

func ValidPlace(p Place) bool { return p == PlaceDen || p == PlaceGrove }

func ValidAction(a Action) bool {
	switch a {
	case ActionIdle, ActionMove, ActionForage, ActionEat:
		return true
	default:
		return false
	}
}

func finite01(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1 && !(v == 0 && math.Signbit(v))
}

func canonicalZero(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}

func Valid(s State) bool {
	if !ValidPlace(s.Place) || !finite01(s.Hunger) {
		return false
	}
	if s.Carrying < 0 || s.Carrying > CarryCap || s.GroveYield < 0 || s.GroveYield > GroveCap {
		return false
	}
	if math.IsNaN(s.RegrowS) || math.IsInf(s.RegrowS, 0) || s.RegrowS < 0 || s.RegrowS >= GroveRegrowS ||
		(s.RegrowS == 0 && math.Signbit(s.RegrowS)) {
		return false
	}
	if s.GroveYield == GroveCap && s.RegrowS != 0 {
		return false
	}
	return true
}

// Advance applies simulated time: hunger rises only while awake and the grove
// regrows regardless of mode, capped at GroveCap. Non-finite or negative time
// inputs are treated as zero and huge finite steps are bounded.
func Advance(s State, dtSec, timeScale float64, awake bool) State {
	if math.IsNaN(s.Hunger) || math.IsInf(s.Hunger, 0) || s.Hunger < 0 {
		s.Hunger = 0
	}
	if s.Hunger > 1 {
		s.Hunger = 1
	}
	s.Hunger = canonicalZero(s.Hunger)
	if !ValidPlace(s.Place) {
		s.Place = PlaceDen
	}
	if s.Carrying < 0 {
		s.Carrying = 0
	}
	if s.Carrying > CarryCap {
		s.Carrying = CarryCap
	}
	if s.GroveYield < 0 {
		s.GroveYield = 0
	}
	if s.GroveYield > GroveCap {
		s.GroveYield = GroveCap
	}
	if math.IsNaN(s.RegrowS) || math.IsInf(s.RegrowS, 0) || s.RegrowS < 0 {
		s.RegrowS = 0
	}
	s.RegrowS = canonicalZero(s.RegrowS)

	if math.IsNaN(dtSec) || math.IsInf(dtSec, 0) || dtSec < 0 {
		dtSec = 0
	}
	dtSec = canonicalZero(dtSec)
	if math.IsNaN(timeScale) || math.IsInf(timeScale, 0) || timeScale < 0 {
		timeScale = 0
	}
	timeScale = canonicalZero(timeScale)
	dtSim := dtSec * timeScale
	if math.IsNaN(dtSim) || dtSim < 0 {
		dtSim = 0
	}
	dtSim = canonicalZero(dtSim)
	if math.IsInf(dtSim, 0) || dtSim > maxSimDt {
		dtSim = maxSimDt
	}

	if awake && dtSim > 0 {
		hunger := s.Hunger + HungerRatePerS*dtSim
		if math.IsNaN(hunger) || hunger < 0 {
			hunger = 0
		}
		if hunger > 1 {
			hunger = 1
		}
		s.Hunger = canonicalZero(hunger)
	}

	if s.GroveYield >= GroveCap {
		s.GroveYield = GroveCap
		s.RegrowS = 0
		return s
	}
	s.RegrowS += dtSim
	if math.IsNaN(s.RegrowS) || math.IsInf(s.RegrowS, 0) || s.RegrowS < 0 {
		s.RegrowS = 0
	}
	for s.RegrowS >= GroveRegrowS && s.GroveYield < GroveCap {
		s.RegrowS -= GroveRegrowS
		s.GroveYield++
	}
	if s.GroveYield >= GroveCap {
		s.GroveYield = GroveCap
		s.RegrowS = 0
	}
	return s
}

// Decide picks the next habitat action from folded world state and hunger.
func Decide(s State) Action {
	if !Valid(s) || s.Hunger < HungerThreshold {
		return ActionIdle
	}
	if s.Carrying > 0 {
		if s.Place == PlaceDen {
			return ActionEat
		}
		return ActionMove
	}
	if s.GroveYield > 0 {
		if s.Place == PlaceDen {
			return ActionMove
		}
		return ActionForage
	}
	if s.Place == PlaceGrove {
		return ActionMove
	}
	return ActionIdle
}

// Apply performs one closed habitat action. Invalid preconditions, invalid
// input states, saturated counters and unknown actions are no-ops so
// forged/foreign records cannot panic, wrap counters or corrupt state.
func Apply(s State, a Action) State {
	if !Valid(s) {
		return s
	}
	const maxCounter = ^uint64(0)
	switch a {
	case ActionMove:
		if s.Moves == maxCounter {
			return s
		}
		if s.Place == PlaceDen {
			s.Place = PlaceGrove
		} else {
			s.Place = PlaceDen
		}
		s.Moves++
	case ActionForage:
		if s.Forages == maxCounter {
			return s
		}
		if s.Place == PlaceGrove && s.GroveYield > 0 && s.Carrying < CarryCap {
			s.GroveYield--
			s.Carrying++
			s.Forages++
		}
	case ActionEat:
		if s.Eats == maxCounter {
			return s
		}
		if s.Place == PlaceDen && s.Carrying > 0 {
			s.Carrying--
			s.Hunger -= MealRestore
			if math.IsNaN(s.Hunger) || s.Hunger < 0 {
				s.Hunger = 0
			}
			s.Hunger = canonicalZero(s.Hunger)
			s.Eats++
		}
	}
	return s
}
