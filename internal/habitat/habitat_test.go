package habitat_test

import (
	"math"
	"testing"

	"buddy/internal/habitat"
)

func TestNewIsValid(t *testing.T) {
	s := habitat.New()
	if !habitat.Valid(s) {
		t.Fatalf("new habitat state invalid: %+v", s)
	}
	if s.Place != habitat.PlaceDen || s.Hunger != habitat.HungerThreshold || s.GroveYield != habitat.GroveCap {
		t.Fatalf("unexpected new state: %+v", s)
	}
}

func TestAdvanceHungerAndRegrow(t *testing.T) {
	s := habitat.New()
	base := s
	awake := habitat.Advance(s, 0.5, 10, true)
	if awake.Hunger <= base.Hunger || !habitat.Valid(awake) {
		t.Fatalf("awake advance did not raise hunger or lost validity: %+v", awake)
	}
	asleep := habitat.Advance(s, 0.5, 10, false)
	if asleep.Hunger != base.Hunger {
		t.Fatalf("sleep advance changed hunger: %+v", asleep)
	}

	empty := habitat.State{Place: habitat.PlaceGrove, GroveYield: 0}
	if !habitat.Valid(empty) {
		t.Fatalf("fixture invalid: %+v", empty)
	}
	step := habitat.Advance(empty, 180, 10, false) // far over the cap; result must saturate
	if step.GroveYield != habitat.GroveCap || step.RegrowS != 0 || !habitat.Valid(step) {
		t.Fatalf("regrowth should fill cap and reset progress: %+v", step)
	}
	one := habitat.Advance(empty, 36, 10, false)
	if one.GroveYield != 1 || one.RegrowS != 0 || !habitat.Valid(one) {
		t.Fatalf("one cadence should yield one berry: %+v", one)
	}
	scaled := habitat.Advance(empty, 180, 2, false) // 360 simulated seconds at scale 2
	if scaled.GroveYield != 1 || scaled.RegrowS != 0 || !habitat.Valid(scaled) {
		t.Fatalf("scale-2 cadence should yield one berry: %+v", scaled)
	}
	full := habitat.New()
	kept := habitat.Advance(full, 1000, 10, true)
	if kept.GroveYield != habitat.GroveCap || kept.RegrowS != 0 {
		t.Fatalf("full grove should cap and reset regrow progress: %+v", kept)
	}
}

func TestAdvanceTimeSafety(t *testing.T) {
	base := habitat.New()
	cases := []struct {
		dt    float64
		scale float64
		awake bool
	}{
		{0, 10, true},
		{-1, 10, true},
		{math.NaN(), 10, true},
		{math.Inf(1), 10, true},
		{0.5, math.NaN(), true},
		{0.5, math.Inf(-1), true},
		{math.Copysign(0, -1), 10, true},
		{2_000_000, 10, true},
		{1e308, 10, true},
	}
	for _, tc := range cases {
		got := habitat.Advance(base, tc.dt, tc.scale, tc.awake)
		if !habitat.Valid(got) {
			t.Fatalf("unsafe advance dt=%v scale=%v -> %+v", tc.dt, tc.scale, got)
		}
		if tc.dt == 0 || tc.dt < 0 || math.IsNaN(tc.dt) || math.IsInf(tc.dt, 0) {
			if got != base {
				t.Fatalf("non-positive/non-finite dt changed state: %+v -> %+v", base, got)
			}
		}
	}
	for _, scale := range []float64{-1, math.NaN(), math.Inf(1)} {
		if got := habitat.Advance(base, 0.5, scale, true); got != base {
			t.Fatalf("invalid scale %v changed state: %+v -> %+v", scale, base, got)
		}
	}
	if got := habitat.Advance(base, 2_000_000, 10, true); got.Hunger != 1 || !habitat.Valid(got) {
		t.Fatalf("finite huge dt did not saturate hunger: %+v", got)
	}
	s := habitat.State{Place: habitat.PlaceGrove, Hunger: math.NaN(), Carrying: 99, GroveYield: -2, RegrowS: math.Inf(1)}
	out := habitat.Advance(s, 0.5, 10, true)
	if !habitat.Valid(out) {
		t.Fatalf("advance must sanitize corrupt state: %+v", out)
	}
	huge := habitat.State{Place: habitat.PlaceDen, GroveYield: 0, RegrowS: 1e300}
	if habitat.Valid(huge) {
		t.Fatalf("huge finite RegrowS should be invalid: %+v", huge)
	}
	repaired := habitat.Advance(huge, 0, 0, false)
	if !habitat.Valid(repaired) || repaired.GroveYield != habitat.GroveCap || repaired.RegrowS != 0 {
		t.Fatalf("advance did not bound/repair huge RegrowS: %+v", repaired)
	}
}

func TestNegativeZeroCanonicalization(t *testing.T) {
	negZero := math.Copysign(0, -1)
	bad := habitat.State{Place: habitat.PlaceDen, Hunger: negZero, GroveYield: 0, RegrowS: negZero}
	if habitat.Valid(bad) {
		t.Fatalf("negative-zero habitat state accepted: %+v", bad)
	}
	out := habitat.Advance(bad, negZero, negZero, false)
	if !habitat.Valid(out) || math.Signbit(out.Hunger) || math.Signbit(out.RegrowS) {
		t.Fatalf("advance did not canonicalize negative zero: %+v", out)
	}
	eat := habitat.State{Place: habitat.PlaceDen, Hunger: habitat.MealRestore, Carrying: 1}
	out = habitat.Apply(eat, habitat.ActionEat)
	if !habitat.Valid(out) || math.Signbit(out.Hunger) || out.Hunger != 0 {
		t.Fatalf("eat produced non-canonical zero hunger: %+v", out)
	}
}

func TestDecideTable(t *testing.T) {
	cases := []struct {
		name string
		s    habitat.State
		want habitat.Action
	}{
		{"not hungry", habitat.State{Place: habitat.PlaceDen, Hunger: 0.1, GroveYield: 2}, habitat.ActionIdle},
		{"hungry carrying at den eats", habitat.State{Place: habitat.PlaceDen, Hunger: 0.5, Carrying: 1}, habitat.ActionEat},
		{"hungry carrying at grove returns", habitat.State{Place: habitat.PlaceGrove, Hunger: 0.5, Carrying: 1}, habitat.ActionMove},
		{"hungry empty den goes to grove", habitat.State{Place: habitat.PlaceDen, Hunger: 0.5, GroveYield: 1}, habitat.ActionMove},
		{"hungry empty grove forages", habitat.State{Place: habitat.PlaceGrove, Hunger: 0.5, GroveYield: 1}, habitat.ActionForage},
		{"hungry no yield grove returns", habitat.State{Place: habitat.PlaceGrove, Hunger: 0.5, GroveYield: 0}, habitat.ActionMove},
		{"hungry no yield den waits", habitat.State{Place: habitat.PlaceDen, Hunger: 0.5, GroveYield: 0}, habitat.ActionIdle},
		{"threshold exact acts", habitat.State{Place: habitat.PlaceDen, Hunger: habitat.HungerThreshold, GroveYield: 1}, habitat.ActionMove},
		{"invalid hunger idle", habitat.State{Place: habitat.PlaceDen, Hunger: math.NaN(), GroveYield: 1}, habitat.ActionIdle},
		{"invalid place idle", habitat.State{Place: habitat.Place(9), Hunger: 0.5, GroveYield: 1}, habitat.ActionIdle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := habitat.Decide(tc.s); got != tc.want {
				t.Fatalf("Decide(%+v) = %v, want %v", tc.s, got, tc.want)
			}
		})
	}
}

func TestApplyTransitionsAndNoOps(t *testing.T) {
	s := habitat.State{Place: habitat.PlaceDen, Hunger: 0.6, GroveYield: 2}
	s = habitat.Apply(s, habitat.ActionMove)
	if s.Place != habitat.PlaceGrove || s.Moves != 1 {
		t.Fatalf("move failed: %+v", s)
	}
	s = habitat.Apply(s, habitat.ActionForage)
	if s.Carrying != 1 || s.GroveYield != 1 || s.Forages != 1 {
		t.Fatalf("forage failed: %+v", s)
	}
	if got := habitat.Apply(s, habitat.ActionForage); got != s {
		t.Fatalf("full carrying should make forage a no-op: %+v -> %+v", s, got)
	}
	s = habitat.Apply(s, habitat.ActionMove)
	if s.Place != habitat.PlaceDen || s.Moves != 2 {
		t.Fatalf("return move failed: %+v", s)
	}
	s = habitat.Apply(s, habitat.ActionEat)
	if s.Carrying != 0 || s.Hunger > habitat.HungerThreshold || s.Eats != 1 {
		t.Fatalf("eat failed: %+v", s)
	}
	if !habitat.Valid(s) {
		t.Fatalf("state invalid after actions: %+v", s)
	}
	before := s
	for _, a := range []habitat.Action{habitat.ActionForage, habitat.ActionEat, habitat.Action(99)} {
		if got := habitat.Apply(before, a); got != before {
			t.Fatalf("invalid action %v changed state: %+v -> %+v", a, before, got)
		}
	}
}

func TestClosedLoopForagesAndEats(t *testing.T) {
	s := habitat.New()
	var actions []habitat.Action
	for i := 0; i < 200000 && s.Eats < 2; i++ {
		s = habitat.Advance(s, 0.5, 10, true)
		a := habitat.Decide(s)
		if a != habitat.ActionIdle {
			actions = append(actions, a)
		}
		s = habitat.Apply(s, a)
		if !habitat.Valid(s) {
			t.Fatalf("loop produced invalid state at step %d: %+v", i, s)
		}
	}
	if s.Eats < 2 || s.Forages < 2 || s.Moves < 4 {
		t.Fatalf("closed loop did not sustain foraging/eating: state=%+v actions=%v", s, actions[:min(len(actions), 12)])
	}
	if s.Hunger > habitat.HungerThreshold {
		t.Fatalf("eating did not reduce hunger below threshold: %+v", s)
	}
}

func TestStringsAndPreconditionNoOps(t *testing.T) {
	if got := habitat.Place(7).String(); got != "unknown" {
		t.Fatalf("unknown place string = %q", got)
	}
	if got := habitat.Action(99).String(); got != "unknown" {
		t.Fatalf("unknown action string = %q", got)
	}
	invalidPlace := habitat.State{Place: habitat.Place(9), Hunger: 0.5, GroveYield: 1}
	if got := habitat.Apply(invalidPlace, habitat.ActionMove); got != invalidPlace {
		t.Fatalf("invalid place action changed state: %+v -> %+v", invalidPlace, got)
	}
	forageAtDen := habitat.State{Place: habitat.PlaceDen, Hunger: 0.6, GroveYield: 2}
	if got := habitat.Apply(forageAtDen, habitat.ActionForage); got != forageAtDen {
		t.Fatalf("forage at den changed state: %+v -> %+v", forageAtDen, got)
	}
	eatAtGrove := habitat.State{Place: habitat.PlaceGrove, Hunger: 0.6, Carrying: 1, GroveYield: 2}
	if got := habitat.Apply(eatAtGrove, habitat.ActionEat); got != eatAtGrove {
		t.Fatalf("eat at grove changed state: %+v -> %+v", eatAtGrove, got)
	}
}

func TestAdvanceSanitizesBounds(t *testing.T) {
	bad := habitat.State{
		Place:      habitat.Place(9),
		Hunger:     -0.5,
		Carrying:   5,
		GroveYield: 5,
		RegrowS:    math.Copysign(0, -1),
	}
	got := habitat.Advance(bad, 0, 0, false)
	want := habitat.State{Place: habitat.PlaceDen, Hunger: 0, Carrying: habitat.CarryCap, GroveYield: habitat.GroveCap}
	if got != want || !habitat.Valid(got) {
		t.Fatalf("advance bounds sanitize = %+v, want %+v", got, want)
	}
	over := habitat.State{Place: habitat.PlaceDen, Hunger: 1.5, GroveYield: 0}
	got = habitat.Advance(over, 0, 0, false)
	if got.Hunger != 1 || !habitat.Valid(got) {
		t.Fatalf("advance hunger upper clamp = %+v", got)
	}
}

func TestValidRejectsCorruptState(t *testing.T) {
	bad := []habitat.State{
		{Place: habitat.Place(7)},
		{Place: habitat.PlaceDen, Hunger: math.NaN()},
		{Place: habitat.PlaceDen, Hunger: math.Inf(1)},
		{Place: habitat.PlaceDen, Hunger: -0.1},
		{Place: habitat.PlaceDen, Hunger: 1.1},
		{Place: habitat.PlaceDen, Carrying: -1},
		{Place: habitat.PlaceDen, Carrying: habitat.CarryCap + 1},
		{Place: habitat.PlaceDen, GroveYield: -1},
		{Place: habitat.PlaceDen, GroveYield: habitat.GroveCap + 1},
		{Place: habitat.PlaceDen, RegrowS: math.NaN()},
		{Place: habitat.PlaceDen, RegrowS: habitat.GroveRegrowS},
		{Place: habitat.PlaceDen, RegrowS: 1e300},
		{Place: habitat.PlaceDen, Hunger: math.Copysign(0, -1)},
		{Place: habitat.PlaceDen, RegrowS: math.Copysign(0, -1)},
		{Place: habitat.PlaceDen, GroveYield: habitat.GroveCap, RegrowS: 1},
	}
	for _, s := range bad {
		if habitat.Valid(s) {
			t.Fatalf("corrupt state accepted: %+v", s)
		}
	}
	for _, a := range []habitat.Action{habitat.Action(0), habitat.ActionMove, habitat.ActionForage, habitat.ActionEat} {
		if !habitat.ValidAction(a) {
			t.Fatalf("valid action rejected: %v", a)
		}
	}
	if habitat.ValidAction(habitat.Action(99)) {
		t.Fatal("unknown action accepted")
	}
}

func TestApplyRejectsInvalidState(t *testing.T) {
	bad := []habitat.State{
		{Place: habitat.PlaceDen, Hunger: math.Inf(1), Carrying: 1, GroveYield: 1},
		{Place: habitat.PlaceGrove, Hunger: 0.6, Carrying: -1, GroveYield: 1},
		{Place: habitat.PlaceGrove, Hunger: 0.6, Carrying: 0, GroveYield: habitat.GroveCap + 1},
		{Place: habitat.PlaceDen, Hunger: 0.6, GroveYield: habitat.GroveCap, RegrowS: 1},
		{Place: habitat.PlaceDen, Hunger: math.NaN(), GroveYield: 2},
	}
	same := func(a, b habitat.State) bool {
		return a.Place == b.Place &&
			(a.Hunger == b.Hunger || (math.IsNaN(a.Hunger) && math.IsNaN(b.Hunger))) &&
			a.Carrying == b.Carrying && a.GroveYield == b.GroveYield &&
			(a.RegrowS == b.RegrowS || (math.IsNaN(a.RegrowS) && math.IsNaN(b.RegrowS))) &&
			a.Moves == b.Moves && a.Forages == b.Forages && a.Eats == b.Eats
	}
	for _, s := range bad {
		for _, a := range []habitat.Action{habitat.ActionMove, habitat.ActionForage, habitat.ActionEat, habitat.Action(99)} {
			if got := habitat.Apply(s, a); !same(got, s) {
				t.Fatalf("invalid state %+v changed by %v: %+v", s, a, got)
			}
		}
		if got := habitat.Decide(s); got != habitat.ActionIdle {
			t.Fatalf("invalid state %+v decided %v, want idle", s, got)
		}
	}
}

func TestApplyCountersDoNotWrap(t *testing.T) {
	max := ^uint64(0)
	cases := []struct {
		name string
		s    habitat.State
		a    habitat.Action
	}{
		{"move", habitat.State{Place: habitat.PlaceDen, Hunger: 0.6, GroveYield: 2, Moves: max}, habitat.ActionMove},
		{"forage", habitat.State{Place: habitat.PlaceGrove, Hunger: 0.6, GroveYield: 1, Forages: max}, habitat.ActionForage},
		{"eat", habitat.State{Place: habitat.PlaceDen, Hunger: 0.6, Carrying: 1, GroveYield: 2, Eats: max}, habitat.ActionEat},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := habitat.Apply(tc.s, tc.a); got != tc.s {
				t.Fatalf("max-counter %s changed state: %+v -> %+v", tc.name, tc.s, got)
			}
		})
	}
}
