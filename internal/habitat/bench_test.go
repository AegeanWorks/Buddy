package habitat_test

import (
	"testing"

	"buddy/internal/habitat"
)

func BenchmarkAdvanceAwake(b *testing.B) {
	s := habitat.State{Place: habitat.PlaceGrove, Hunger: 0.1, GroveYield: 0, RegrowS: 10}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = habitat.Advance(s, 0.5, 10, true)
	}
}

func BenchmarkAdvanceAsleepNoop(b *testing.B) {
	s := habitat.New()
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = habitat.Advance(s, 0.5, 10, false)
	}
}

func BenchmarkApplyAction(b *testing.B) {
	cases := []struct {
		name string
		s    habitat.State
		a    habitat.Action
	}{
		{"move", habitat.State{Place: habitat.PlaceDen, Hunger: 0.5, GroveYield: 2}, habitat.ActionMove},
		{"forage", habitat.State{Place: habitat.PlaceGrove, Hunger: 0.5, GroveYield: 2}, habitat.ActionForage},
		{"eat", habitat.State{Place: habitat.PlaceDen, Hunger: 0.8, Carrying: 1, GroveYield: 2}, habitat.ActionEat},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = habitat.Apply(tc.s, tc.a)
			}
		})
	}
}
