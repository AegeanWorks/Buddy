package core_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

// P1: a plan-step decision fold must never rewind PolicyConsumedID past a newer
// think result consumed as plan_active while the plan was paused.
func TestPlanStepFoldDoesNotRewindConsumedThink(t *testing.T) {
	cfg := actionLoopCfg()
	adv := givePlan(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationSelf}, "")
	st1, em1, _ := core.Reduce(cfg, adv, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	adopted := foldEmitted(t, cfg, st1, em1)
	if adopted.Plan == nil {
		t.Fatalf("setup: plan not adopted: %+v", em1)
	}

	// A newer think T2 arrives while the plan is paused behind a pending notice.
	const t2 = "t-00000000000000aa"
	paused := giveAdvice(adopted, t2, core.LLMRecommendationRest, 0.9, core.LLMReasonLowEnergy)
	paused.PendingNotice = strings.Repeat("e", 64)
	p2, em2, effs2 := core.Reduce(cfg, paused, []core.Event{core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)}})
	if len(effs2) != 1 {
		t.Fatalf("paused tick did not fall back to deterministic notice: effects=%+v em=%+v", effs2, em2)
	}
	sawPlanActive := false
	for _, ev := range em2 {
		if d, ok := ev.(core.PolicyDecision); ok && d.ThinkID == t2 && d.Reason == core.PolicyReasonPlanActive && !d.Applied {
			sawPlanActive = true
		}
	}
	if !sawPlanActive {
		t.Fatalf("T2 not consumed as plan_active: %+v", em2)
	}
	folded2 := foldEmitted(t, cfg, p2, em2)
	if folded2.LLM == nil || folded2.LLM.PolicyConsumedID != t2 || folded2.LLM.PolicyRejected != 1 {
		t.Fatalf("after plan_active: llm=%+v", folded2.LLM)
	}

	// Next tick executes the plan's only step (self) and clears the plan.
	p3, em3, effs3 := core.Reduce(cfg, folded2, []core.Event{core.Tick{Ts: 2000, Dt: int64(500 * time.Millisecond)}})
	if len(effs3) != 1 || effs3[0].KindName != "self" {
		t.Fatalf("step tick effects = %+v, want self journal", effs3)
	}
	folded3 := foldEmitted(t, cfg, p3, em3)
	if folded3.Plan != nil {
		t.Fatalf("plan not completed: %+v", folded3.Plan)
	}
	if folded3.LLM.PolicyConsumedID != t2 {
		t.Fatalf("plan-step fold rewound PolicyConsumedID: got %q, want %q (T1=%s)", folded3.LLM.PolicyConsumedID, t2, testPolicyThinkID)
	}
	if folded3.LLM.PolicyApplied != 2 || folded3.LLM.PolicyRejected != 1 {
		t.Fatalf("counters after step = applied %d rejected %d, want 2/1", folded3.LLM.PolicyApplied, folded3.LLM.PolicyRejected)
	}

	// Next quiet tick must NOT re-apply T2 (previously rewind resurrected it).
	_, em4, effs4 := core.Reduce(cfg, folded3, []core.Event{core.Tick{Ts: 2500, Dt: int64(500 * time.Millisecond)}})
	if len(effs4) != 0 {
		t.Fatalf("consumed T2 re-applied after plan completion: effects=%+v", effs4)
	}
	if _, _, has := policyDecisionIn(em4); has {
		t.Fatalf("consumed T2 re-decided after plan completion: %+v", em4)
	}
	folded4 := foldEmitted(t, cfg, folded3, em4)
	if folded4.LLM.PolicyApplied != 2 || folded4.LLM.PolicyRejected != 1 {
		t.Fatalf("counters after quiet tick = applied %d rejected %d, want 2/1", folded4.LLM.PolicyApplied, folded4.LLM.PolicyRejected)
	}
}

// P2: multiple Ticks in one Reduce batch must advance plan steps exactly like
// one-Tick-per-batch live execution.
func TestPlanMultiTickBatchMatchesLiveOneTickBatches(t *testing.T) {
	cfg := actionLoopCfg()
	tick := func(ts int64) core.Tick { return core.Tick{Ts: ts, Dt: int64(500 * time.Millisecond)} }

	// Adoption + a later step: one batch [Tick1, Tick2] vs live [Tick1] then [Tick2].
	advTwo := givePlan(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationSelf, core.PolicyActionWait}, "")
	live1, emL1, _ := core.Reduce(cfg, advTwo, []core.Event{tick(1000)})
	live1 = foldEmitted(t, cfg, live1, emL1)
	live2, emL2, _ := core.Reduce(cfg, live1, []core.Event{tick(1500)})
	live2 = foldEmitted(t, cfg, live2, emL2)
	live3, emL3, _ := core.Reduce(cfg, live2, []core.Event{tick(2000)})
	live3 = foldEmitted(t, cfg, live3, emL3)
	if live1.Plan == nil || live1.Plan.CreatedTick != 1 || live1.Plan.UpdatedTick != 1 {
		t.Fatalf("live adopted plan = %+v, want Created/Updated 1", live1.Plan)
	}
	if live2.Plan == nil || live2.Plan.Next != 1 || live2.Plan.UpdatedTick != 2 {
		t.Fatalf("live after step0 plan = %+v, want Next 1 Updated 2", live2.Plan)
	}
	if live3.Plan != nil || live3.LLM.PolicyApplied != 3 {
		t.Fatalf("live after step1 plan=%+v applied=%d, want nil/3", live3.Plan, live3.LLM.PolicyApplied)
	}

	// Merged batch: all three Ticks in one Reduce call.
	m1, emM1, _ := core.Reduce(cfg, advTwo, []core.Event{tick(1000), tick(1500)})
	m1 = foldEmitted(t, cfg, m1, emM1)
	if !reflect.DeepEqual(m1.Plan, live2.Plan) {
		t.Fatalf("merged first two ticks plan = %+v, live = %+v", m1.Plan, live2.Plan)
	}
	if !reflect.DeepEqual(m1.LLM, live2.LLM) {
		t.Fatalf("merged first two ticks LLM = %+v, live = %+v", m1.LLM, live2.LLM)
	}
	if m1.LastAction != live2.LastAction || m1.JournalCount != live2.JournalCount {
		t.Fatalf("merged first two ticks state diverged: action=%v/%v journals=%d/%d",
			m1.LastAction, live2.LastAction, m1.JournalCount, live2.JournalCount)
	}

	// Two later steps merged in one batch from the live adopted state.
	merged23, emM23, _ := core.Reduce(cfg, live1, []core.Event{tick(1500), tick(2000)})
	merged23 = foldEmitted(t, cfg, merged23, emM23)
	if !reflect.DeepEqual(merged23.Plan, live3.Plan) {
		t.Fatalf("merged ticks 2-3 plan = %+v, live = %+v", merged23.Plan, live3.Plan)
	}
	if !reflect.DeepEqual(merged23.LLM, live3.LLM) {
		t.Fatalf("merged ticks 2-3 LLM = %+v, live = %+v", merged23.LLM, live3.LLM)
	}
	if merged23.LastAction != live3.LastAction || merged23.JournalCount != live3.JournalCount ||
		merged23.CommitmentActive != live3.CommitmentActive {
		t.Fatalf("merged ticks 2-3 state diverged: action=%v/%v journals=%d/%d commit=%v/%v",
			merged23.LastAction, live3.LastAction, merged23.JournalCount, live3.JournalCount,
			merged23.CommitmentActive, live3.CommitmentActive)
	}
}

// P2: a plan must not survive GoalRetired in the same batch as adoption, and a
// PlanSet bound to a missing goal must be inert.
func TestPlanSetRequiresExistingGoal(t *testing.T) {
	cfg := actionLoopCfg()
	base := planGoalState(t, cfg, "g-learn")
	adv := givePlan(base, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationSelf}, "g-learn")
	st, em, _ := core.Reduce(cfg, adv, []core.Event{
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
		core.GoalRetired{ID: "g-learn", Provenance: core.ProvenanceOperator},
	})
	final := foldEmitted(t, cfg, st, em)
	if final.Plan != nil {
		t.Fatalf("plan adopted for goal retired in same batch: %+v", final.Plan)
	}
	for _, g := range final.Goals {
		if g.ID == "g-learn" {
			t.Fatalf("goal not retired: %+v", final.Goals)
		}
	}

	// Standalone PlanSet with a non-existent goal (even with matching PD payload)
	// is inert.
	st2 := policyState()
	st2.LLM = &core.LLMState{
		LastThinkID:      testPolicyThinkID,
		PolicyConsumedID: testPolicyThinkID,
		LastPolicyAction: core.PolicyActionPlan,
		LastPolicyReason: core.PolicyReasonOK,
		LastPlan:         []string{core.LLMRecommendationSelf},
		LastGoalID:       "g-missing",
	}
	st2.TickCount = 1
	out, _, _ := core.Reduce(cfg, st2, []core.Event{core.PlanSet{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, GoalID: "g-missing",
		Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 1,
	}})
	if out.Plan != nil {
		t.Fatalf("PlanSet with missing goal adopted: %+v", out.Plan)
	}
}

// P1: an addressed world-source Perceived with an invalid task hash must never
// become a pending world notice (which would emit an illegal world-request and
// halt the runner).
func TestWorldSourceInvalidHashNeverNoticed(t *testing.T) {
	for _, adapter := range []string{config.WorldAdapterWorkspace, config.WorldAdapterHTTP} {
		cfg := actionLoopCfg()
		cfg.WorldAdapter = adapter
		source := core.WorldSourceForAdapter(adapter)
		st := policyState()
		next, em, _ := core.Reduce(cfg, st, []core.Event{
			core.Perceived{Source: source, Hash: "bad", Size: 10, IsNovel: true},
			core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
		})
		if next.PendingNotice != "" || next.PendingSource != "" {
			t.Fatalf("%s invalid-hash task became pending: notice=%q source=%q", adapter, next.PendingNotice, next.PendingSource)
		}
		if next.World != nil && (len(next.World.Queued) != 0 || len(next.World.Pending) != 0) {
			t.Fatalf("%s invalid-hash task queued: %+v", adapter, next.World)
		}
		ignored := false
		for _, ev := range em {
			if ni, ok := ev.(core.NovelIgnored); ok && ni.Hash == "bad" {
				ignored = true
			}
			if c, ok := ev.(core.Committed); ok && c.Target == "bad" {
				t.Fatalf("%s invalid-hash task committed: %+v", adapter, c)
			}
		}
		if !ignored {
			t.Fatalf("%s invalid-hash task not surfaced NovelIgnored: %+v", adapter, em)
		}
		// A following tick emits no effect request and never halts.
		_, em2, effects := core.Reduce(cfg, next, []core.Event{core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)}})
		if len(effects) != 0 {
			t.Fatalf("%s invalid-hash task emitted effects: %+v", adapter, effects)
		}
		for _, ev := range em2 {
			if h, ok := ev.(core.Halted); ok {
				t.Fatalf("%s invalid-hash task halted: %+v", adapter, h)
			}
			if er, ok := ev.(core.EffectRequested); ok && er.Type == core.WorldEffectRequest {
				t.Fatalf("%s invalid-hash task requested world effect: %+v", adapter, er)
			}
		}
	}
}

// P3: a step decision whose ThinkID/Proposal does not match the active step is
// a state no-op.
func TestPlanStepDecisionMustMatchActiveStep(t *testing.T) {
	cfg := actionLoopCfg()
	base := policyState()
	base.LLM = &core.LLMState{LastThinkID: testPolicyThinkID, PolicyConsumedID: testPolicyThinkID}
	base.TickCount = 2
	base.Plan = &core.Plan{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID,
		Steps: []string{core.LLMRecommendationSelf}, Next: 0, CreatedTick: 1, UpdatedTick: 1,
	}
	before := base.Clone()
	cases := []core.PolicyDecision{
		{ThinkID: "t-0000000000000000", Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: base.Plan.ID, StepIndex: 0, Tick: 2},
		{ThinkID: testPolicyThinkID, Proposal: core.PolicyActionWait, Action: core.PolicyActionWait, Applied: true, Reason: core.PolicyReasonOK, PlanID: base.Plan.ID, StepIndex: 0, Tick: 2},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationWait, Applied: false, Reason: core.PolicyReasonNoPendingNotice, PlanID: base.Plan.ID, StepIndex: 0, Tick: 2},
	}
	for i, c := range cases {
		out, _, _ := core.Reduce(cfg, base, []core.Event{c})
		if !reflect.DeepEqual(out, before) {
			t.Fatalf("mismatched step decision %d changed state: plan=%+v llm=%+v", i, out.Plan, out.LLM)
		}
	}
	// Additional edge cases: step decisions must be inert when no plan is
	// active, when the plan id is not the active plan's, or when the step index
	// is out of bounds even with otherwise valid fields.
	inactive := base.Clone()
	inactive.Plan = nil
	inactiveBefore := inactive.Clone()
	inactiveCases := []core.PolicyDecision{
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: base.Plan.ID, StepIndex: 0, Tick: 2},
	}
	for i, c := range inactiveCases {
		out, _, _ := core.Reduce(cfg, inactive, []core.Event{c})
		if !reflect.DeepEqual(out, inactiveBefore) {
			t.Fatalf("step decision with inactive plan %d changed state: plan=%+v llm=%+v", i, out.Plan, out.LLM)
		}
	}
	extraCases := []core.PolicyDecision{
		// Wrong plan id (not the active plan).
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: "p-0000000000000000", StepIndex: 0, Tick: 2},
		// Step index out of bounds (plan has 1 step).
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: base.Plan.ID, StepIndex: 1, Tick: 2},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: false, Reason: core.PolicyReasonIllegalAction, PlanID: base.Plan.ID, StepIndex: 2, Tick: 2},
	}
	for i, c := range extraCases {
		out, _, _ := core.Reduce(cfg, base, []core.Event{c})
		if !reflect.DeepEqual(out, before) {
			t.Fatalf("out-of-range/foreign step decision %d changed state: plan=%+v llm=%+v", i, out.Plan, out.LLM)
		}
	}
	// The matching decision still works.
	good := core.PolicyDecision{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: base.Plan.ID, StepIndex: 0, Tick: 2}
	out, _, _ := core.Reduce(cfg, base, []core.Event{good})
	if out.Plan != nil || out.LLM.PolicyApplied != 1 {
		t.Fatalf("matching step decision fold = plan %+v llm %+v", out.Plan, out.LLM)
	}
}

// A PlanSet bound to an existing goal that does not match the accepted
// completion's GoalID is inert; matching the accepted completion adopts when
// the goal exists.
func TestPlanSetGoalBindingMustMatchAcceptedCompletion(t *testing.T) {
	cfg := actionLoopCfg()
	base := planGoalState(t, cfg, "g-learn")
	const otherGoal = "g-other"
	base, _, _ = core.Reduce(cfg, base, []core.Event{
		core.GoalSet{ID: otherGoal, Text: "other goal", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
	})
	base.TickCount = 2
	base.LLM = &core.LLMState{
		LastThinkID:      testPolicyThinkID,
		PolicyConsumedID: testPolicyThinkID,
		LastPolicyAction: core.PolicyActionPlan,
		LastPolicyReason: core.PolicyReasonOK,
		LastPlan:         []string{core.LLMRecommendationSelf},
		LastGoalID:       "g-learn",
	}
	// Goal exists but differs from the accepted completion: inert.
	mismatch, _, _ := core.Reduce(cfg, base, []core.Event{core.PlanSet{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, GoalID: otherGoal,
		Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 2,
	}})
	if mismatch.Plan != nil {
		t.Fatalf("PlanSet with unbound goal adopted: %+v", mismatch.Plan)
	}
	// Matching goal and existing goal: adopts.
	matched, _, _ := core.Reduce(cfg, base, []core.Event{core.PlanSet{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, GoalID: "g-learn",
		Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 2,
	}})
	if matched.Plan == nil || matched.Plan.GoalID != "g-learn" || matched.Plan.CreatedTick != 2 {
		t.Fatalf("PlanSet with matching bound goal = %+v", matched.Plan)
	}
}

// P2: a notice whose source does not match the configured adapter is not
// addressed and must never be re-queued as an addressed world task on halt or
// commitment deadline.
func TestMismatchedWorldSourceNotRequeuedOnHaltOrDeadline(t *testing.T) {
	cfg := actionLoopCfg()
	cfg.WorldAdapter = config.WorldAdapterHTTP
	hash := strings.Repeat("a", 64)

	// Halt path: pending mismatched-source notice.
	st := policyState()
	st.PendingNotice = hash
	st.PendingSource = core.WorldSourceWorkspace
	halted, _, _ := core.Reduce(cfg, st, []core.Event{core.Halted{Reason: core.HaltCaps}})
	if halted.World != nil && len(halted.World.Queued) != 0 {
		t.Fatalf("mismatched-source notice queued on halt: %+v", halted.World)
	}
	resumed, _, effsR := core.Reduce(cfg, halted, []core.Event{
		core.Resume{Cause: core.CauseOperator},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	for _, er := range effsR {
		if er.Type == core.WorldEffectRequest {
			t.Fatalf("resume emitted outbound world-request for mismatched source: %+v", er)
		}
	}
	if resumed.World != nil && len(resumed.World.Queued) != 0 {
		t.Fatalf("resume promoted mismatched-source task: %+v", resumed.World)
	}

	// Commitment deadline path.
	stD := policyState()
	stD.PendingNotice = hash
	stD.PendingSource = core.WorldSourceWorkspace
	stD.CommitmentActive = true
	stD.CommitmentAction = core.ActionNoticed
	stD.CommitmentTarget = hash
	stD.CommitmentDeadlineS = 0
	_, _, effsD := core.Reduce(cfg, stD, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	for _, er := range effsD {
		if er.Type == core.WorldEffectRequest {
			t.Fatalf("deadline emitted world-request for mismatched source: %+v", er)
		}
	}

	// Control: a matching http-source pending notice IS re-queued on halt.
	stM := policyState()
	stM.PendingNotice = hash
	stM.PendingSource = core.WorldSourceHTTP
	haltedM, _, _ := core.Reduce(cfg, stM, []core.Event{core.Halted{Reason: core.HaltCaps}})
	if haltedM.World == nil || len(haltedM.World.Queued) != 1 || haltedM.World.Queued[0] != hash {
		t.Fatalf("matching http-source notice not re-queued on halt: %+v", haltedM.World)
	}
}

// A deferred plan body step must not execute or emit a step decision once the
// plan is cleared/retired later in the same batch.
func TestDeferredPlanBodyDoesNotExecuteAfterGoalRetiredInBatch(t *testing.T) {
	cfg := actionLoopCfg()
	cfg.HabitatEnabled = true
	base := planGoalState(t, cfg, "g-learn")
	adv := givePlan(base, testPolicyThinkID, core.LLMRecommendationMove, 0.8, core.LLMReasonHunger, []string{core.LLMRecommendationMove, core.PolicyActionWait}, "g-learn")
	st, em, _ := core.Reduce(cfg, adv, []core.Event{
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
		core.GoalRetired{ID: "g-learn", Provenance: core.ProvenanceOperator},
		core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)},
	})
	for _, ev := range em {
		if d, ok := ev.(core.PolicyDecision); ok && d.PlanID != "" {
			t.Fatalf("step decision emitted for a plan retired in the same batch: %+v (em=%+v)", d, em)
		}
	}
	folded := foldEmitted(t, cfg, st, em)
	if folded.Plan != nil {
		t.Fatalf("plan adopted despite goal retirement: %+v", folded.Plan)
	}
}

// A plan adopted by a Tick in the same batch as a halt must not survive the
// halt (or Resume), and a PlanCleared(halted) is recorded.
func TestPlanAdoptionInHaltModeDoesNotSurviveResume(t *testing.T) {
	cfg := actionLoopCfg()
	base := planGoalState(t, cfg, "g-learn")
	adv := givePlan(base, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationSelf}, "g-learn")
	st, em, _ := core.Reduce(cfg, adv, []core.Event{
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
		core.Halted{Reason: core.HaltCaps},
		core.Resume{Cause: core.CauseOperator},
	})
	sawHaltedClear := false
	for _, ev := range em {
		if pc, ok := ev.(core.PlanCleared); ok && pc.Reason == core.PlanClearHalted {
			sawHaltedClear = true
		}
	}
	if !sawHaltedClear {
		t.Fatalf("halt did not emit PlanCleared(halted): %+v", em)
	}
	folded := foldEmitted(t, cfg, st, em)
	if folded.Mode != core.ModeAwake || folded.Plan != nil {
		t.Fatalf("plan survived halt+resume: mode=%v plan=%+v", folded.Mode, folded.Plan)
	}
}

// Replaying [Perceived, Committed, Tick, EffectRequested] in one batch must
// equal live group-by-group folding: the already-folded commitment for the
// selected notice is kept, not superseded and double-broken.
func TestNotifiedCommitmentReplayMatchesLive(t *testing.T) {
	cfg := actionLoopCfg()
	gen := core.Genesis{OrganismID: "buddy-c1", SoftIdentity: "curious"}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{gen})
	stA, emA, _ := core.Reduce(cfg, st, []core.Event{core.Perceived{Hash: "h1", Size: 10, IsNovel: true}})
	liveA := foldEmitted(t, cfg, stA, emA)
	stB, emB, _ := core.Reduce(cfg, liveA, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	liveB := foldEmitted(t, cfg, stB, emB)
	log := append([]core.Event{gen}, core.Perceived{Hash: "h1", Size: 10, IsNovel: true})
	log = append(log, emA...)
	log = append(log, core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)})
	log = append(log, emB...)
	rep, _, _ := core.Reduce(cfg, core.NewState(), log)
	if !reflect.DeepEqual(rep, liveB) {
		t.Fatalf("notified replay diverged:\nlive active=%v kept=%d broken=%d notice=%q\nreplay active=%v kept=%d broken=%d notice=%q",
			liveB.CommitmentActive, liveB.CommitmentsKept, liveB.CommitmentsBroken, liveB.PendingNotice,
			rep.CommitmentActive, rep.CommitmentsKept, rep.CommitmentsBroken, rep.PendingNotice)
	}
	if !liveB.CommitmentActive || liveB.CommitmentsBroken != 0 {
		t.Fatalf("live notified state = active=%v broken=%d, want active/no-break", liveB.CommitmentActive, liveB.CommitmentsBroken)
	}
}

// A plan-step record without a Tick stamp must leave UpdatedTick unchanged so
// folding it with or without a trailing Tick in the batch is identical.
func TestPlanStepMissingTickStampKeepsUpdatedTick(t *testing.T) {
	cfg := actionLoopCfg()
	base := policyState()
	base.LLM = &core.LLMState{
		LastThinkID:      testPolicyThinkID,
		PolicyConsumedID: testPolicyThinkID,
		LastPolicyAction: core.PolicyActionPlan,
		LastPolicyReason: core.PolicyReasonOK,
		LastPlan:         []string{core.LLMRecommendationSelf, core.PolicyActionWait},
	}
	base.TickCount = 3
	base.Plan = &core.Plan{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID,
		Steps: []string{core.LLMRecommendationSelf, core.PolicyActionWait}, Next: 0,
		CreatedTick: 3, UpdatedTick: 3,
	}
	step := core.PolicyDecision{
		ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf,
		Action: core.LLMRecommendationSelf, Effect: "write-journal",
		Applied: true, Reason: core.PolicyReasonOK, PlanID: base.Plan.ID, StepIndex: 0,
	}
	// With a trailing Tick in the same batch vs alone: UpdatedTick stays 3.
	withTick, _, _ := core.Reduce(cfg, base, []core.Event{step, core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)}})
	alone, _, _ := core.Reduce(cfg, base, []core.Event{step})
	if withTick.Plan == nil || alone.Plan == nil {
		t.Fatalf("plan cleared unexpectedly: withTick=%+v alone=%+v", withTick.Plan, alone.Plan)
	}
	if withTick.Plan.UpdatedTick != 3 || alone.Plan.UpdatedTick != 3 {
		t.Fatalf("Tick-less step stamp updated tick: withTick=%d alone=%d, want 3", withTick.Plan.UpdatedTick, alone.Plan.UpdatedTick)
	}
	if !reflect.DeepEqual(withTick.Plan, alone.Plan) {
		t.Fatalf("Tick-less step fold batch-dependent: withTick=%+v alone=%+v", withTick.Plan, alone.Plan)
	}
}

func TestPlanSetRequiresCreatedTick(t *testing.T) {
	cfg := actionLoopCfg()
	base := policyState()
	base.LLM = &core.LLMState{
		LastThinkID:      testPolicyThinkID,
		PolicyConsumedID: testPolicyThinkID,
		LastPolicyAction: core.PolicyActionPlan,
		LastPolicyReason: core.PolicyReasonOK,
		LastPlan:         []string{core.LLMRecommendationSelf},
	}
	base.TickCount = 2
	out, _, _ := core.Reduce(cfg, base, []core.Event{core.PlanSet{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationSelf},
	}})
	if out.Plan != nil {
		t.Fatalf("PlanSet without CreatedTick adopted: %+v", out.Plan)
	}
	out2, _, _ := core.Reduce(cfg, base, []core.Event{core.PlanSet{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationSelf}, CreatedTick: 5,
	}})
	if out2.Plan != nil {
		t.Fatalf("PlanSet with future CreatedTick adopted: %+v", out2.Plan)
	}
}

// Real-log contract: live execution folds each Tick group's emitted records
// (Session.Preview), and the persisted log contains those Committed records
// between Tick groups. Full-log replay in one Reduce call must therefore equal
// live state across a noticed-commitment deadline break.
func TestNoticedCommitmentDeadlinePersistedLogReplayMatchesLive(t *testing.T) {
	cfg := actionLoopCfg()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	gen := core.Genesis{OrganismID: "buddy-replay", SoftIdentity: "curious"}
	hash := taskHash('a')

	// Prefix: genesis + one warm-up tick + a completed think advising "wait".
	// The advice lets the next quiet tick promote the task and commit the notice
	// without deliberating it yet (replay-reachable pending world notice).
	log := []core.Event{
		gen,
		core.Tick{Ts: 100, Dt: int64(500 * time.Millisecond)},
		core.ThinkRequested{ID: testPolicyThinkID, RequestTick: 1, DeadlineMs: 10000, NextDueAwakeS: 100},
		core.ThinkCompleted{ID: testPolicyThinkID, Recommendation: core.LLMRecommendationWait, Confidence: 0.9, Reason: core.LLMReasonOther, Model: "m", PromptSHA256: strings.Repeat("a", 64)},
	}
	live, _, _ := core.Reduce(cfg, core.NewState(), log)
	applyGroup := func(group []core.Event) []core.Event {
		next, em, _ := core.Reduce(cfg, live, group)
		log = append(log, group...)
		log = append(log, em...)
		folded, _, _ := core.Reduce(cfg, next, em)
		live = folded
		return em
	}

	// Group 1: an addressed world task arrives with a quiet Tick; the wait advice
	// is applied, so the task is promoted and committed but not deliberated.
	em1 := applyGroup([]core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: hash, Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	if !live.CommitmentActive || live.CommitmentTarget != hash || live.PendingNotice != hash {
		t.Fatalf("after group 1: active=%v target=%q pending=%q em=%+v", live.CommitmentActive, live.CommitmentTarget, live.PendingNotice, em1)
	}
	if !sawCommitted(em1, hash) {
		t.Fatalf("group 1 did not emit Committed for the task: %+v", em1)
	}

	// Group 2: a long awake tick crosses the commitment deadline. The commitment
	// breaks, the task is re-queued and re-promoted in the same tick, and the
	// organism falls asleep (so the re-promoted notice stays pending).
	em2 := applyGroup([]core.Event{core.Tick{Ts: 501000, Dt: int64(500 * time.Second)}})
	if !sawCommitmentBrokenDeadline(em2, hash) {
		t.Fatalf("group 2 did not break the notice commitment at deadline: %+v", em2)
	}
	if live.CommitmentsBroken != 1 || live.PendingNotice != hash || !live.CommitmentActive || live.CommitmentTarget != hash || live.Mode != core.ModeAsleep {
		t.Fatalf("after group 2: broken=%d pending=%q active=%v target=%q mode=%v", live.CommitmentsBroken, live.PendingNotice, live.CommitmentActive, live.CommitmentTarget, live.Mode)
	}

	// Full-log replay in one Reduce call must reproduce live state exactly.
	replayed, _, _ := core.Reduce(cfg, core.NewState(), log)
	if !reflect.DeepEqual(replayed, live) {
		t.Fatalf("persisted-log replay diverged from live:\nlive active=%v target=%q broken=%d pending=%q mode=%v\nreplay active=%v target=%q broken=%d pending=%q mode=%v",
			live.CommitmentActive, live.CommitmentTarget, live.CommitmentsBroken, live.PendingNotice, live.Mode,
			replayed.CommitmentActive, replayed.CommitmentTarget, replayed.CommitmentsBroken, replayed.PendingNotice, replayed.Mode)
	}
}

func sawCommitted(evs []core.Event, hash string) bool {
	for _, ev := range evs {
		if c, ok := ev.(core.Committed); ok && c.Action == core.ActionNoticed && c.Target == hash {
			return true
		}
	}
	return false
}

func sawCommitmentBrokenDeadline(evs []core.Event, hash string) bool {
	for _, ev := range evs {
		if b, ok := ev.(core.CommitmentBroken); ok && b.Action == core.ActionNoticed && b.Target == hash && b.Reason == "deadline" {
			return true
		}
	}
	return false
}
