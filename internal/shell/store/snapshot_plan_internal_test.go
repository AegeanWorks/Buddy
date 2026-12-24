package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/core"
)

func validPlanForTest() *core.Plan {
	return &core.Plan{
		ID:          "p-0123456789abcdef",
		ThinkID:     "t-0123456789abcdef",
		GoalID:      "g-learn",
		Steps:       []string{core.LLMRecommendationSelf, core.PolicyActionWait},
		Next:        1,
		CreatedTick: 2,
		UpdatedTick: 3,
	}
}

func TestSnapshotRoundTripsValidPlan(t *testing.T) {
	st := core.NewState()
	st.Plan = validPlanForTest()
	st.LLM = &core.LLMState{LastPlan: []string{core.LLMRecommendationSelf}, LastGoalID: "g-learn"}
	snap := sealedSnapshotForTest(t, st)
	if err := snap.Validate(); err != nil {
		t.Fatalf("valid plan snapshot rejected: %v", err)
	}
	dir := t.TempDir()
	if err := WriteSnapshot(dir, snap); err != nil {
		t.Fatalf("write valid plan snapshot: %v", err)
	}
	loaded, err := LoadSnapshot(dir)
	if err != nil {
		t.Fatalf("load valid plan snapshot: %v", err)
	}
	if loaded == nil || loaded.State.Plan == nil || loaded.State.Plan.ID != "p-0123456789abcdef" ||
		loaded.State.Plan.Next != 1 || len(loaded.State.Plan.Steps) != 2 ||
		loaded.State.Plan.Steps[0] != core.LLMRecommendationSelf || loaded.State.Plan.GoalID != "g-learn" {
		t.Fatalf("plan snapshot roundtrip = %+v", loaded.State.Plan)
	}
	if loaded.State.LLM == nil || len(loaded.State.LLM.LastPlan) != 1 || loaded.State.LLM.LastGoalID != "g-learn" {
		t.Fatalf("LLM plan proposal fields lost: %+v", loaded.State.LLM)
	}
}

func TestSnapshotRejectsInvalidPlanState(t *testing.T) {
	st := core.NewState()
	if err := sealedSnapshotForTest(t, st).Validate(); err != nil {
		t.Fatalf("nil plan snapshot rejected: %v", err)
	}
	st.Plan = validPlanForTest()
	if err := sealedSnapshotForTest(t, st).Validate(); err != nil {
		t.Fatalf("valid plan snapshot rejected: %v", err)
	}

	mutate := func(fn func(*core.Plan)) *core.Plan {
		p := validPlanForTest()
		fn(p)
		return p
	}
	invalids := []*core.Plan{
		mutate(func(p *core.Plan) { p.ID = "bad" }),
		mutate(func(p *core.Plan) { p.ThinkID = "bad" }),
		mutate(func(p *core.Plan) { p.GoalID = "bad id" }),
		mutate(func(p *core.Plan) { p.Steps = nil }),
		mutate(func(p *core.Plan) { p.Steps = []string{core.LLMRecommendationAbstain} }),
		mutate(func(p *core.Plan) { p.Steps = []string{"bogus"} }),
		mutate(func(p *core.Plan) {
			p.Steps = []string{core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf}
			p.Next = 0
		}),
		mutate(func(p *core.Plan) { p.Next = 2 }),
		mutate(func(p *core.Plan) { p.Next = -1 }),
		mutate(func(p *core.Plan) { p.Next = 0; p.CreatedTick = 0 }),
		mutate(func(p *core.Plan) { p.UpdatedTick = 1 }),
	}
	for i, invalid := range invalids {
		st.Plan = invalid
		bad := sealedSnapshotForTest(t, st)
		if err := bad.Validate(); !errors.Is(err, ErrSnapshotCorrupt) {
			t.Fatalf("invalid plan #%d error = %v, want ErrSnapshotCorrupt", i, err)
		}
		dir := t.TempDir()
		b, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSnapshot(dir); !errors.Is(err, ErrSnapshotCorrupt) {
			t.Fatalf("LoadSnapshot invalid plan #%d error = %v, want ErrSnapshotCorrupt", i, err)
		}
	}
}

func TestSnapshotLegacyJSONOmitsPlan(t *testing.T) {
	st := core.NewState()
	snap := sealedSnapshotForTest(t, st)
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"plan"`) || strings.Contains(string(b), `"last_plan"`) {
		t.Fatalf("legacy snapshot JSON must omit plan: %s", b)
	}
}
