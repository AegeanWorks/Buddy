package core_test

import (
	"fmt"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestGoalSetRetireUpsertAndCap(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.GoalSet{ID: "g1", Text: "rest well", Provenance: "operator", Mutability: core.GoalMutabilityFixed, Ts: 10},
	})
	if len(st.Goals) != 1 || st.Goals[0].ID != "g1" || st.Goals[0].Text != "rest well" || st.Goals[0].Ts != 10 {
		t.Fatalf("GoalSet not folded: %+v", st.Goals)
	}
	// Upsert same id replaces in place (no duplicate, order preserved).
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.GoalSet{ID: "g1", Text: "rest more", Provenance: "operator", Mutability: core.GoalMutabilityAdjustable, Ts: 11},
	})
	if len(st.Goals) != 1 || st.Goals[0].Text != "rest more" || st.Goals[0].Mutability != core.GoalMutabilityAdjustable {
		t.Fatalf("GoalSet upsert failed: %+v", st.Goals)
	}
	// Cap drops the oldest goal when a new id overflows GoalCap.
	for i := 0; i < core.GoalCap+4; i++ {
		st, _, _ = core.Reduce(cfg, st, []core.Event{
			core.GoalSet{ID: fmt.Sprintf("gn-%d", i), Text: "t", Provenance: "operator", Mutability: core.GoalMutabilityFixed},
		})
	}
	if len(st.Goals) != core.GoalCap {
		t.Fatalf("goals not capped: %d > %d", len(st.Goals), core.GoalCap)
	}
	last := st.Goals[len(st.Goals)-1]
	if last.ID != fmt.Sprintf("gn-%d", core.GoalCap+3) {
		t.Fatalf("newest goal not retained: %+v", last)
	}
	for _, g := range st.Goals {
		if g.ID == "g1" {
			t.Fatal("oldest goal should have been evicted by the cap")
		}
	}
	// Retire removes only the matching id; missing id is a state no-op.
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.GoalRetired{ID: last.ID}})
	if len(st.Goals) != core.GoalCap-1 {
		t.Fatalf("GoalRetired did not remove goal: %d", len(st.Goals))
	}
	before := len(st.Goals)
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.GoalRetired{ID: "missing"}})
	if len(st.Goals) != before {
		t.Fatal("retiring a missing goal must not change state")
	}
}

func TestGoalFoldIsValueSafe(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.GoalSet{ID: "g1", Text: "original", Provenance: "operator", Mutability: core.GoalMutabilityFixed},
	})
	out, _, _ := core.Reduce(cfg, st, []core.Event{
		core.GoalSet{ID: "g2", Text: "second", Provenance: "operator", Mutability: core.GoalMutabilityFixed},
	})
	out.Goals[0].Text = "mutated"
	if len(st.Goals) != 1 || st.Goals[0].Text != "original" {
		t.Fatalf("Reduce mutated caller's goal slice: %+v", st.Goals)
	}
	retired, _, _ := core.Reduce(cfg, out, []core.Event{core.GoalRetired{ID: "g1"}})
	if len(out.Goals) != 2 || len(retired.Goals) != 1 || retired.Goals[0].ID != "g2" {
		t.Fatalf("retire mutated input or wrong result: in=%+v out=%+v", out.Goals, retired.Goals)
	}
}
