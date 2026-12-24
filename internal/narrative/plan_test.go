package narrative_test

import (
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/narrative"
	"buddy/internal/shell/store"
)

func thinkForPlan(id string, plan []string, goal string) core.ThinkCompleted {
	return core.ThinkCompleted{
		ID:             id,
		Recommendation: core.LLMRecommendationSelf,
		Confidence:     0.8,
		Reason:         core.LLMReasonGoalFocus,
		Model:          "m",
		PromptSHA256:   strings.Repeat("a", 64),
		Plan:           plan,
		GoalID:         goal,
	}
}

func thinkRequest(id string) core.ThinkRequested {
	return core.ThinkRequested{ID: id, RequestTick: 1, DeadlineMs: 1000, NextDueAwakeS: 10}
}

func TestNarrativeScriptsPlanClaim(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	gen := core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}
	ps := core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", GoalID: "g-learn", Steps: []string{core.LLMRecommendationSelf, core.LLMRecommendationJournal}, CreatedTick: 1}
	decPlan := core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, Applied: true, Reason: core.PolicyReasonOK}
	step0 := core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: ps.ID, StepIndex: 0, Tick: 2}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "GoalSet", Event: core.GoalSet{ID: "g-learn", Text: "learn", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed}},
		{Seq: 3, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 500}},
		{Seq: 4, Kind: "ThinkRequested", Event: thinkRequest("t-0123456789abcdef")},
		{Seq: 5, Kind: "ThinkCompleted", Event: thinkForPlan("t-0123456789abcdef", ps.Steps, "g-learn")},
		{Seq: 6, Kind: "PolicyDecision", Event: decPlan},
		{Seq: 7, Kind: "PlanSet", Event: ps},
		{Seq: 8, Kind: "PolicyDecision", Event: step0},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs))
	if st.Plan == nil || st.Plan.Next != 1 {
		t.Fatalf("setup: folded plan = %+v", st.Plan)
	}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I adopted") {
			found = true
			for _, want := range []string{
				"I adopted 1 plan(s) and executed 1 applied and 0 rejected plan step(s)",
				"my current plan is p-0123456789abcdef (goal g-learn, next 1/2)",
				"logged at seq 8",
			} {
				if !strings.Contains(c.Text, want) {
					t.Fatalf("plan claim missing %q: %q", want, c.Text)
				}
			}
			if len(c.Cites) != 3 || c.Cites[0] != 6 || c.Cites[1] != 7 || c.Cites[2] != 8 {
				t.Fatalf("plan claim cites = %v, want [6 7 8]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing plan claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

func TestNarrativeRejectedStepCountsAndClearsPlan(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	gen := core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}
	ps := core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", GoalID: "g-learn", Steps: []string{core.LLMRecommendationSelf, core.LLMRecommendationJournal}, CreatedTick: 1}
	step0 := core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: ps.ID, StepIndex: 0, Tick: 2}
	step1Bad := core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationJournal, Applied: false, Reason: core.PolicyReasonNoPendingNotice, PlanID: ps.ID, StepIndex: 1, Tick: 3}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "GoalSet", Event: core.GoalSet{ID: "g-learn", Text: "learn", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed}},
		{Seq: 3, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 500}},
		{Seq: 4, Kind: "ThinkRequested", Event: thinkRequest("t-0123456789abcdef")},
		{Seq: 5, Kind: "ThinkCompleted", Event: thinkForPlan("t-0123456789abcdef", ps.Steps, "g-learn")},
		{Seq: 6, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, Applied: true, Reason: core.PolicyReasonOK}},
		{Seq: 7, Kind: "PlanSet", Event: ps},
		{Seq: 8, Kind: "PolicyDecision", Event: step0},
		{Seq: 9, Kind: "PolicyDecision", Event: step1Bad},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs))
	if st.Plan != nil {
		t.Fatalf("setup: rejected step should clear folded plan, got %+v", st.Plan)
	}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I adopted") {
			found = true
			for _, want := range []string{
				"I adopted 1 plan(s) and executed 1 applied and 1 rejected plan step(s)",
				"my current plan is none",
				"logged at seq 9",
			} {
				if !strings.Contains(c.Text, want) {
					t.Fatalf("plan claim missing %q: %q", want, c.Text)
				}
			}
			if len(c.Cites) != 4 || c.Cites[0] != 6 || c.Cites[1] != 7 || c.Cites[2] != 8 || c.Cites[3] != 9 {
				t.Fatalf("plan claim cites = %v, want [6 7 8 9]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing plan claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

func TestNarrativePlanClearedAndInvalid(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 500}},
		{Seq: 3, Kind: "ThinkRequested", Event: thinkRequest("t-0123456789abcdef")},
		{Seq: 4, Kind: "ThinkCompleted", Event: thinkForPlan("t-0123456789abcdef", []string{core.LLMRecommendationSelf}, "")},
		{Seq: 5, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, Applied: true, Reason: core.PolicyReasonOK}},
		{Seq: 6, Kind: "PlanSet", Event: core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 1}},
		{Seq: 7, Kind: "PlanCleared", Event: core.PlanCleared{ID: "p-0123456789abcdef", Reason: core.PlanClearStale}},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs))
	if st.Plan != nil {
		t.Fatalf("setup: cleared plan should be nil, got %+v", st.Plan)
	}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "my current plan is none (last cleared: stale)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("cleared plan claim missing:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}

	// Invalid plan state is claimed as invalid, cited to plan/step records.
	// A corrupt snapshot (not a fold result) is simulated by assigning it.
	st.Plan = &core.Plan{ID: "bad", ThinkID: "bad", Steps: []string{core.LLMRecommendationSelf}, Next: 9, CreatedTick: 0, UpdatedTick: 0}
	nInvalid := narrative.Build(cfg, rs, st)
	invalidFound := false
	for _, c := range nInvalid.Claims {
		if strings.Contains(c.Text, "My plan state is invalid") && strings.Contains(c.Text, "I adopted 1 plan(s)") {
			invalidFound = true
		}
	}
	if !invalidFound {
		t.Fatalf("invalid plan claim missing:\n%s", narrative.Render(nInvalid))
	}
	if u := nInvalid.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

func TestNarrativeRejectedPlanSetNotCountedAsAdopted(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	// PlanSet folded before any Tick is rejected by the reducer; the claim must
	// not count it as an adopted plan.
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "PlanSet", Event: core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", Steps: []string{core.LLMRecommendationSelf}}},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs))
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I adopted 0 plan(s)") {
			found = true
		}
	}
	if !found {
		t.Fatalf("rejected PlanSet counted as adopted:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}

	// A forged PlanSet payload is ignored; the matching one adopts; a mismatched
	// step decision is ignored exactly as the reducer ignores it.
	rs2 := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 500}},
		{Seq: 3, Kind: "ThinkRequested", Event: thinkRequest("t-0123456789abcdef")},
		{Seq: 4, Kind: "ThinkCompleted", Event: thinkForPlan("t-0123456789abcdef", []string{core.LLMRecommendationSelf, core.PolicyActionWait}, "")},
		{Seq: 5, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, Applied: true, Reason: core.PolicyReasonOK}},
		// Forged PlanSet payload (steps differ from the accepted completion): not adopted.
		{Seq: 6, Kind: "PlanSet", Event: core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", Steps: []string{core.LLMRecommendationWait}, CreatedTick: 1}},
		// Second PlanSet matches the accepted completion and adopts (1).
		{Seq: 7, Kind: "PlanSet", Event: core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", Steps: []string{core.LLMRecommendationSelf, core.PolicyActionWait}, CreatedTick: 1}},
		// Mismatched step decision (Proposal wait at step 0 where the plan step is self): ignored.
		{Seq: 8, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.PolicyActionWait, Action: core.PolicyActionWait, Applied: true, Reason: core.PolicyReasonOK, PlanID: "p-0123456789abcdef", StepIndex: 0, Tick: 2}},
	}
	st2, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs2))
	if st2.Plan == nil || st2.Plan.Next != 0 {
		t.Fatalf("setup: rs2 folded plan = %+v", st2.Plan)
	}
	n2 := narrative.Build(cfg, rs2, st2)
	found2 := false
	for _, c := range n2.Claims {
		if strings.Contains(c.Text, "I adopted") {
			found2 = true
			if !strings.Contains(c.Text, "I adopted 1 plan(s) and executed 0 applied and 0 rejected plan step(s)") {
				t.Fatalf("plan replay counts = %q", c.Text)
			}
		}
	}
	if !found2 {
		t.Fatalf("missing plan claim:\n%s", narrative.Render(n2))
	}
	if u := n2.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

// A shape-close but reducer-invalid decision must not be counted by the
// narrative plan replay (validation parity with ValidPolicyDecision).
func TestNarrativePlanFoldValidationParity(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 500}},
		{Seq: 3, Kind: "ThinkRequested", Event: thinkRequest("t-0123456789abcdef")},
		{Seq: 4, Kind: "ThinkCompleted", Event: thinkForPlan("t-0123456789abcdef", []string{core.LLMRecommendationSelf}, "")},
		// Invalid: applied plan decision must not carry an effect.
		{Seq: 5, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK}},
		{Seq: 6, Kind: "PlanSet", Event: core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 1}},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs))
	if st.Plan != nil {
		t.Fatalf("setup: invalid decision must not adopt a plan, got %+v", st.Plan)
	}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I adopted") {
			found = true
			if !strings.Contains(c.Text, "I adopted 0 plan(s)") {
				t.Fatalf("invalid plan decision counted as adoption: %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("missing plan claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

// A late ThinkCompleted for a timed-out think id is ignored by the reducer and
// must not replace the accepted last think in the narrative replay.
func TestNarrativePlanFoldIgnoresLateThinkCompleted(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	const thinkA = "t-0123456789abcdef"
	const thinkB = "t-1111111111111111"
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 500}},
		{Seq: 3, Kind: "ThinkRequested", Event: thinkRequest(thinkA)},
		{Seq: 4, Kind: "ThinkCompleted", Event: thinkForPlan(thinkA, []string{core.LLMRecommendationSelf}, "")},
		{Seq: 5, Kind: "ThinkRequested", Event: thinkRequest(thinkB)},
		{Seq: 6, Kind: "ThinkTimedOut", Event: core.ThinkTimedOut{ID: thinkB}},
		// Late completion for the timed-out id: reducer folds Ignored++ (does not
		// replace LastThinkID).
		{Seq: 7, Kind: "ThinkCompleted", Event: thinkForPlan(thinkB, []string{core.LLMRecommendationWait}, "")},
		{Seq: 8, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: thinkA, Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, Applied: true, Reason: core.PolicyReasonOK}},
		{Seq: 9, Kind: "PlanSet", Event: core.PlanSet{ID: "p-0123456789abcdef", ThinkID: thinkA, Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 1}},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs))
	if st.Plan == nil || st.Plan.ThinkID != thinkA {
		t.Fatalf("setup: folded plan = %+v", st.Plan)
	}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I adopted") {
			found = true
			if !strings.Contains(c.Text, "I adopted 1 plan(s)") {
				t.Fatalf("late ignored completion broke adoption count: %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("missing plan claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

// A PlanSet logged after Halt in the same batch is rejected by the reducer
// (ModeHalt guard); the narrative plan replay must not count it as adopted.
func TestNarrativePlanFoldHaltRejectsAdoption(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "GoalSet", Event: core.GoalSet{ID: "g-learn", Text: "learn", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed}},
		{Seq: 3, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 500}},
		{Seq: 4, Kind: "ThinkRequested", Event: thinkRequest("t-0123456789abcdef")},
		{Seq: 5, Kind: "ThinkCompleted", Event: thinkForPlan("t-0123456789abcdef", []string{core.LLMRecommendationSelf}, "g-learn")},
		{Seq: 6, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, Applied: true, Reason: core.PolicyReasonOK}},
		{Seq: 7, Kind: "Halted", Event: core.Halted{Reason: core.HaltCaps}},
		{Seq: 8, Kind: "PlanSet", Event: core.PlanSet{ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", GoalID: "g-learn", Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 1}},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), eventsOf(rs))
	if st.Plan != nil || st.Mode != core.ModeHalt {
		t.Fatalf("setup: halted fold must not adopt a plan: mode=%v plan=%+v", st.Mode, st.Plan)
	}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I adopted") {
			found = true
			if !strings.Contains(c.Text, "I adopted 0 plan(s)") {
				t.Fatalf("halted PlanSet counted as adopted: %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("missing plan claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

func eventsOf(rs []store.Sequenced) []core.Event {
	evs := make([]core.Event, 0, len(rs))
	for _, r := range rs {
		evs = append(evs, r.Event)
	}
	return evs
}
