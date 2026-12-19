package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestOperatorOnlyGoalAndMemoryFold(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	invalid := []core.Event{
		core.GoalSet{ID: "g1", Text: "from inbox", Provenance: "inbox", Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: "g2", Text: "bad mutability", Provenance: core.ProvenanceOperator, Mutability: "other"},
		core.GoalSet{ID: "", Text: "missing id", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: "g3", Text: "", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.Remembered{ID: "m1", Text: "from inbox", Provenance: "inbox"},
		core.Remembered{ID: "", Text: "missing id", Provenance: core.ProvenanceOperator},
		core.Remembered{ID: "m2", Text: "", Provenance: core.ProvenanceOperator},
	}
	out, _, _ := core.Reduce(cfg, st, invalid)
	if len(out.Goals) != 0 || len(out.Memories) != 0 {
		t.Fatalf("non-operator/invalid records must be no-ops: goals=%+v memories=%+v", out.Goals, out.Memories)
	}
	out, _, _ = core.Reduce(cfg, out, []core.Event{
		core.GoalSet{ID: "g1", Text: "rest well", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityAdjustable},
		core.Remembered{ID: "m1", Text: "sky is blue", Provenance: core.ProvenanceOperator},
	})
	if len(out.Goals) != 1 || len(out.Memories) != 1 {
		t.Fatalf("valid operator records should fold: goals=%+v memories=%+v", out.Goals, out.Memories)
	}
}
