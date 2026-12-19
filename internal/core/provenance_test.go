package core_test

import (
	"strings"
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
		core.GoalSet{ID: "bad/id", Text: "bad id", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: strings.Repeat("g", core.OperatorIDMaxLen+1), Text: "long id", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: "g3", Text: "", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: "g3", Text: "   ", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: "g3", Text: "line\nbreak", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: "g3", Text: strings.Repeat("x", core.GoalTextMaxRunes+1), Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.Remembered{ID: "m1", Text: "from inbox", Provenance: "inbox"},
		core.Remembered{ID: "", Text: "missing id", Provenance: core.ProvenanceOperator},
		core.Remembered{ID: "bad/id", Text: "bad id", Provenance: core.ProvenanceOperator},
		core.Remembered{ID: "m2", Text: "   ", Provenance: core.ProvenanceOperator},
		core.Remembered{ID: "m2", Text: "line\nbreak", Provenance: core.ProvenanceOperator},
		core.Remembered{ID: "m2", Text: strings.Repeat("x", core.MemoryTextMaxRunes+1), Provenance: core.ProvenanceOperator},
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
	badReplace := []core.Event{
		core.GoalSet{ID: "g1", Text: "evil", Provenance: "inbox", Mutability: core.GoalMutabilityFixed},
		core.GoalSet{ID: "g1", Text: "   ", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.GoalRetired{ID: "g1", Provenance: "inbox"},
		core.Remembered{ID: "m1", Text: "evil", Provenance: "inbox"},
		core.Remembered{ID: "m1", Text: "   ", Provenance: core.ProvenanceOperator},
		core.Forgotten{ID: "m1", Provenance: "inbox"},
	}
	out, _, _ = core.Reduce(cfg, out, badReplace)
	if len(out.Goals) != 1 || out.Goals[0].Text != "rest well" || len(out.Memories) != 1 || out.Memories[0].Text != "sky is blue" {
		t.Fatalf("invalid replacement/retire must leave existing records unchanged: goals=%+v memories=%+v", out.Goals, out.Memories)
	}
	out, _, _ = core.Reduce(cfg, out, []core.Event{
		core.GoalRetired{ID: "g1", Provenance: core.ProvenanceOperator},
		core.Forgotten{ID: "m1", Provenance: core.ProvenanceOperator},
	})
	if len(out.Goals) != 0 || len(out.Memories) != 0 {
		t.Fatalf("operator retire/forget should remove records: goals=%+v memories=%+v", out.Goals, out.Memories)
	}
	// Empty provenance remains accepted for legacy v1 retirement records.
	legacy, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.GoalSet{ID: "g1", Text: "legacy", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
		core.Remembered{ID: "m1", Text: "legacy", Provenance: core.ProvenanceOperator},
		core.GoalRetired{ID: "g1"},
		core.Forgotten{ID: "m1"},
	})
	if len(legacy.Goals) != 0 || len(legacy.Memories) != 0 {
		t.Fatalf("legacy provenance-less retire/forget should still apply: goals=%+v memories=%+v", legacy.Goals, legacy.Memories)
	}
}
