package core_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
)

func givePlan(st core.State, id, proposal string, conf float64, reason string, plan []string, goalID string) core.State {
	st = giveAdvice(st, id, proposal, conf, reason)
	st.LLM.LastPlan = append([]string(nil), plan...)
	st.LLM.LastGoalID = goalID
	return st
}

func planSetIn(evs []core.Event) (core.PlanSet, bool) {
	for _, ev := range evs {
		if ps, ok := ev.(core.PlanSet); ok {
			return ps, true
		}
	}
	return core.PlanSet{}, false
}

func planClearedIn(evs []core.Event) (core.PlanCleared, bool) {
	for _, ev := range evs {
		if pc, ok := ev.(core.PlanCleared); ok {
			return pc, true
		}
	}
	return core.PlanCleared{}, false
}

func clonePlan(p *core.Plan) *core.Plan {
	v := *p
	v.Steps = append([]string(nil), p.Steps...)
	return &v
}

func planGoalState(t *testing.T, cfg config.Config, goalID string) core.State {
	t.Helper()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Genesis{OrganismID: "buddy-plan", SoftIdentity: "curious"},
		core.GoalSet{ID: goalID, Text: "learn the world", Provenance: core.ProvenanceOperator, Mutability: core.GoalMutabilityFixed},
	})
	return st
}

func TestPolicyEffectIntentsNoticeSources(t *testing.T) {
	inboxHash := strings.Repeat("a", 64)
	socialHash := strings.Repeat("b", 64)
	wsHash := strings.Repeat("c", 64)

	// inbox + journal: applied write-journal noticed, notice consumed.
	cfg := actionLoopCfg()
	base := policyState()
	st := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationJournal, 0.8, core.LLMReasonNoveltyPending)
	st.PendingNotice = inboxHash
	st1, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec, decIdx, ok := policyDecisionIn(em)
	if !ok || !dec.Applied || dec.Action != core.LLMRecommendationJournal || dec.Effect != "write-journal" || dec.Reason != core.PolicyReasonOK {
		t.Fatalf("inbox journal decision = %+v (ok=%v)", dec, ok)
	}
	req, reqIdx, ok := effectRequestIn(em, "write-journal")
	if !ok || req.KindName != "noticed" || decIdx > reqIdx || len(effs) != 1 || st1.PendingNotice != "" {
		t.Fatalf("inbox journal effect = %+v em=%+v effects=%+v notice=%q", req, em, effs, st1.PendingNotice)
	}
	if st1.LastAction != core.ActionNoticed {
		t.Fatalf("inbox journal LastAction = %v", st1.LastAction)
	}

	// inbox + reply: rejected wrong_notice_kind, deterministic fallback notices the item.
	stR := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationReply, 0.8, core.LLMReasonWorldTask)
	stR.PendingNotice = inboxHash
	_, emR, effsR := core.Reduce(cfg, stR, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decR, decIdxR, ok := policyDecisionIn(emR)
	if !ok || decR.Applied || decR.Reason != core.PolicyReasonWrongNoticeKind || decR.Action != "" || decR.Effect != "" {
		t.Fatalf("inbox reply decision = %+v (ok=%v)", decR, ok)
	}
	reqR, reqIdxR, ok := effectRequestIn(emR, "write-journal")
	if !ok || reqR.KindName != "noticed" || decIdxR > reqIdxR || len(effsR) != 1 {
		t.Fatalf("inbox reply fallback = em=%+v effects=%+v", emR, effsR)
	}
	foldedR := foldEmitted(t, cfg, stR, emR)
	if foldedR.LLM.PolicyRejected != 1 {
		t.Fatalf("inbox reply rejection counters = %+v", foldedR.LLM)
	}

	// inbox + world_request: rejected wrong_notice_kind.
	stW := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationWorldRequest, 0.8, core.LLMReasonWorldTask)
	stW.PendingNotice = inboxHash
	_, emW, _ := core.Reduce(cfg, stW, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if decW, _, ok := policyDecisionIn(emW); !ok || decW.Applied || decW.Reason != core.PolicyReasonWrongNoticeKind {
		t.Fatalf("inbox world_request decision = %+v (ok=%v)", decW, ok)
	}

	// social + reply: applied write-message to the pending peer.
	stS := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationReply, 0.8, core.LLMReasonWorldTask)
	stS.PendingNotice = socialHash
	stS.PendingFrom = "peer-a"
	_, emS, effsS := core.Reduce(cfg, stS, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decS, decIdxS, ok := policyDecisionIn(emS)
	if !ok || !decS.Applied || decS.Action != core.LLMRecommendationReply || decS.Effect != "write-message" || decS.Reason != core.PolicyReasonOK {
		t.Fatalf("social reply decision = %+v (ok=%v)", decS, ok)
	}
	reqS, reqIdxS, ok := effectRequestIn(emS, "write-message")
	if !ok || reqS.To != "peer-a" || reqS.KindName != "reply" || decIdxS > reqIdxS || len(effsS) != 1 {
		t.Fatalf("social reply effect = %+v em=%+v effects=%+v", reqS, emS, effsS)
	}

	// social + journal: journals are allowed for any pending notice kind.
	stSJ := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationJournal, 0.8, core.LLMReasonWorldTask)
	stSJ.PendingNotice = socialHash
	stSJ.PendingFrom = "peer-a"
	_, emSJ, _ := core.Reduce(cfg, stSJ, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if d, _, ok := policyDecisionIn(emSJ); !ok || !d.Applied || d.Effect != "write-journal" {
		t.Fatalf("social journal decision = %+v (ok=%v)", d, ok)
	}
	if _, _, ok := effectRequestIn(emSJ, "write-message"); ok {
		t.Fatalf("social journal emitted write-message: %+v", emSJ)
	}

	// workspace + world_request: applied world-request inline artifact.
	wcfg := actionLoopCfg()
	wcfg.WorldAdapter = config.WorldAdapterWorkspace
	stWS := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationWorldRequest, 0.8, core.LLMReasonWorldTask)
	stWS.PendingNotice = wsHash
	stWS.PendingSource = core.WorldSourceWorkspace
	_, emWS, effsWS := core.Reduce(wcfg, stWS, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decWS, decIdxWS, ok := policyDecisionIn(emWS)
	if !ok || !decWS.Applied || decWS.Action != core.LLMRecommendationWorldRequest || decWS.Effect != core.WorldEffectRequest {
		t.Fatalf("workspace world_request decision = %+v (ok=%v)", decWS, ok)
	}
	reqWS, reqIdxWS, ok := effectRequestIn(emWS, core.WorldEffectRequest)
	if !ok || reqWS.TaskHash != wsHash || reqWS.Delivery != core.DeliveryInlineTrusted || decIdxWS > reqIdxWS || len(effsWS) != 1 {
		t.Fatalf("workspace world_request effect = %+v em=%+v effects=%+v", reqWS, emWS, effsWS)
	}

	// http + world_request: applied world-request async delivery.
	hcfg := actionLoopCfg()
	hcfg.WorldAdapter = config.WorldAdapterHTTP
	stH := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationWorldRequest, 0.8, core.LLMReasonWorldTask)
	stH.PendingNotice = wsHash
	stH.PendingSource = core.WorldSourceHTTP
	_, emH, effsH := core.Reduce(hcfg, stH, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decH, _, ok := policyDecisionIn(emH)
	if !ok || !decH.Applied || decH.Action != core.LLMRecommendationWorldRequest || decH.Effect != core.WorldEffectRequest {
		t.Fatalf("http world_request decision = %+v (ok=%v)", decH, ok)
	}
	reqH, _, ok := effectRequestIn(emH, core.WorldEffectRequest)
	if !ok || reqH.TaskHash != wsHash || reqH.Delivery != core.DeliveryAsync || len(effsH) != 1 {
		t.Fatalf("http world_request effect = %+v effects=%+v", reqH, effsH)
	}

	// noticed regression: workspace pending still yields world-request; http too.
	for _, tc := range []struct {
		source   string
		cfg      config.Config
		delivery core.DeliveryClass
	}{
		{core.WorldSourceWorkspace, wcfg, core.DeliveryInlineTrusted},
		{core.WorldSourceHTTP, hcfg, core.DeliveryAsync},
	} {
		stN := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationNoticed, 0.8, core.LLMReasonWorldTask)
		stN.PendingNotice = wsHash
		stN.PendingSource = tc.source
		_, emN, _ := core.Reduce(tc.cfg, stN, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
		d, _, ok := policyDecisionIn(emN)
		if !ok || !d.Applied || d.Effect != core.WorldEffectRequest {
			t.Fatalf("%s noticed decision = %+v (ok=%v)", tc.source, d, ok)
		}
		reqN, _, ok := effectRequestIn(emN, core.WorldEffectRequest)
		if !ok || reqN.Delivery != tc.delivery {
			t.Fatalf("%s noticed effect = %+v (ok=%v)", tc.source, reqN, ok)
		}
	}

	// Mismatched adapter: an http-source pending notice under a workspace adapter is
	// not an enabled world source; noticed falls back to write-journal, world_request rejects.
	stMix := giveAdvice(base, testPolicyThinkID, core.LLMRecommendationWorldRequest, 0.8, core.LLMReasonWorldTask)
	stMix.PendingNotice = wsHash
	stMix.PendingSource = core.WorldSourceHTTP
	_, emMix, _ := core.Reduce(wcfg, stMix, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if d, _, ok := policyDecisionIn(emMix); !ok || d.Applied || d.Reason != core.PolicyReasonWrongNoticeKind {
		t.Fatalf("mismatched-adapter world_request decision = %+v (ok=%v)", d, ok)
	}
}

func TestPlanAdoptionExecutionAndCompletion(t *testing.T) {
	cfg := actionLoopCfg()
	base := planGoalState(t, cfg, "g-learn")
	adv := givePlan(base, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationSelf, core.PolicyActionWait}, "g-learn")

	// Tick 1: adoption only (no journal yet).
	st1, em1, effs1 := core.Reduce(cfg, adv, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	dec1, decIdx1, ok := policyDecisionIn(em1)
	if !ok || !dec1.Applied || dec1.Action != core.PolicyActionPlan || dec1.Reason != core.PolicyReasonOK || dec1.Effect != "" || dec1.PlanID != "" {
		t.Fatalf("plan adoption decision = %+v (ok=%v)", dec1, ok)
	}
	ps, psIdx, ok := func() (core.PlanSet, int, bool) {
		for i, ev := range em1 {
			if v, is := ev.(core.PlanSet); is {
				return v, i, true
			}
		}
		return core.PlanSet{}, -1, false
	}()
	if !ok || !core.ValidPlanID(ps.ID) || ps.ThinkID != testPolicyThinkID || ps.GoalID != "g-learn" ||
		!reflect.DeepEqual(ps.Steps, []string{core.LLMRecommendationSelf, core.PolicyActionWait}) {
		t.Fatalf("PlanSet = %+v (ok=%v)", ps, ok)
	}
	if decIdx1 > psIdx {
		t.Fatalf("PolicyDecision (%d) after PlanSet (%d)", decIdx1, psIdx)
	}
	if len(effs1) != 0 || st1.LastAction != core.ActionIdle {
		t.Fatalf("adoption tick acted: effects=%+v action=%v", effs1, st1.LastAction)
	}
	folded1 := foldEmitted(t, cfg, st1, em1)
	if folded1.Plan == nil || folded1.Plan.ID != ps.ID || folded1.Plan.Next != 0 || folded1.Plan.GoalID != "g-learn" ||
		!core.ValidPlan(folded1.Plan) {
		t.Fatalf("adopted plan = %+v", folded1.Plan)
	}
	if folded1.LLM.PolicyApplied != 1 || folded1.LLM.PolicyConsumedID != testPolicyThinkID {
		t.Fatalf("adoption policy state = %+v", folded1.LLM)
	}

	// Tick 2: executes step 0 (self journal + commitment).
	st2, em2, effs2 := core.Reduce(cfg, folded1, []core.Event{core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)}})
	dec2, decIdx2, ok := policyDecisionIn(em2)
	if !ok || !dec2.Applied || dec2.Action != core.LLMRecommendationSelf || dec2.Effect != "write-journal" ||
		dec2.PlanID != ps.ID || dec2.StepIndex != 0 || dec2.Reason != core.PolicyReasonOK {
		t.Fatalf("step 0 decision = %+v (ok=%v)", dec2, ok)
	}
	req2, reqIdx2, ok := effectRequestIn(em2, "write-journal")
	if !ok || req2.KindName != "self" || decIdx2 > reqIdx2 || len(effs2) != 1 {
		t.Fatalf("step 0 effect = %+v em=%+v effects=%+v", req2, em2, effs2)
	}
	folded2 := foldEmitted(t, cfg, st2, em2)
	if folded2.Plan == nil || folded2.Plan.Next != 1 {
		t.Fatalf("plan after step 0 = %+v", folded2.Plan)
	}
	if folded2.LLM.PolicyApplied != 2 || folded2.CommitmentAction != core.ActionSelf {
		t.Fatalf("state after step 0 = %+v commit=%v", folded2.LLM, folded2.CommitmentAction)
	}

	// Tick 3: executes step 1 (wait) and completes the plan.
	st3, em3, effs3 := core.Reduce(cfg, folded2, []core.Event{core.Tick{Ts: 2000, Dt: int64(500 * time.Millisecond)}})
	dec3, _, ok := policyDecisionIn(em3)
	if !ok || !dec3.Applied || dec3.Action != core.PolicyActionWait || dec3.PlanID != ps.ID || dec3.StepIndex != 1 {
		t.Fatalf("step 1 decision = %+v (ok=%v)", dec3, ok)
	}
	if len(effs3) != 0 {
		t.Fatalf("wait step emitted effects: %+v", effs3)
	}
	folded3 := foldEmitted(t, cfg, st3, em3)
	if folded3.Plan != nil {
		t.Fatalf("plan not cleared after completion: %+v", folded3.Plan)
	}
	if folded3.LLM.PolicyApplied != 3 {
		t.Fatalf("policy applied = %d, want 3", folded3.LLM.PolicyApplied)
	}
	// Tick 4: no plan, no advice → no policy decision.
	_, em4, _ := core.Reduce(cfg, folded3, []core.Event{core.Tick{Ts: 2500, Dt: int64(500 * time.Millisecond)}})
	if _, _, again := policyDecisionIn(em4); again {
		t.Fatalf("policy decided after plan completion: %+v", em4)
	}

	// Full-log replay of ticks 1-3 in one batch equals live state.
	logEvs := append([]core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}}, em1...)
	logEvs = append(logEvs, core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)})
	logEvs = append(logEvs, em2...)
	logEvs = append(logEvs, core.Tick{Ts: 2000, Dt: int64(500 * time.Millisecond)})
	logEvs = append(logEvs, em3...)
	replayed, _, _ := core.Reduce(cfg, adv, logEvs)
	if !reflect.DeepEqual(replayed.Plan, folded3.Plan) || !reflect.DeepEqual(replayed.LLM, folded3.LLM) ||
		replayed.LastAction != folded3.LastAction || replayed.JournalCount != folded3.JournalCount {
		t.Fatalf("plan replay diverged:\nlive plan=%+v llm=%+v action=%v journals=%d\nreplay plan=%+v llm=%+v action=%v journals=%d",
			folded3.Plan, folded3.LLM, folded3.LastAction, folded3.JournalCount,
			replayed.Plan, replayed.LLM, replayed.LastAction, replayed.JournalCount)
	}
}

func TestPlanRejectionsUnknownGoalInvalidStepsAndActivePlan(t *testing.T) {
	cfg := actionLoopCfg()
	base := planGoalState(t, cfg, "g-learn")

	// Unknown goal: rejected without a PlanSet.
	st := givePlan(base, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationSelf}, "g-missing")
	st1, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if dec, _, ok := policyDecisionIn(em); !ok || dec.Applied || dec.Reason != core.PolicyReasonUnknownGoal || dec.Action != "" {
		t.Fatalf("unknown-goal decision = %+v (ok=%v)", dec, ok)
	}
	if _, ok := planSetIn(em); ok {
		t.Fatalf("unknown-goal plan still emitted PlanSet: %+v", em)
	}
	if len(effs) != 0 {
		t.Fatalf("unknown-goal adoption acted: %+v", effs)
	}
	if foldEmitted(t, cfg, st1, em).LLM.PolicyRejected != 1 {
		t.Fatal("unknown-goal rejection not counted")
	}

	// Invalid steps (too many, abstain, bogus): rejected plan_invalid.
	for _, plan := range [][]string{
		{core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf},
		{core.LLMRecommendationSelf, core.LLMRecommendationAbstain},
		{core.LLMRecommendationSelf, "bogus"},
	} {
		stI := givePlan(base, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, plan, "")
		_, emI, _ := core.Reduce(cfg, stI, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
		if dec, _, ok := policyDecisionIn(emI); !ok || dec.Applied || dec.Reason != core.PolicyReasonPlanInvalid {
			t.Fatalf("invalid plan %v decision = %+v (ok=%v)", plan, dec, ok)
		}
		if _, ok := planSetIn(emI); ok {
			t.Fatalf("invalid plan %v emitted PlanSet", plan)
		}
	}

	// Active plan + new advice: consumed with plan_active; plan untouched; deterministic runs.
	// Adopt a self-step plan through the reducer, then pause it with a real
	// pending notice (a lone Perceived resolves at end-of-batch), so the
	// paused state is replay-reachable instead of hand-constructed.
	adv := givePlan(base, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationSelf}, "")
	stA, emA, _ := core.Reduce(cfg, adv, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	foldedA := foldEmitted(t, cfg, stA, emA)
	if foldedA.Plan == nil {
		t.Fatal("setup: plan not adopted")
	}
	pSt, pEm, _ := core.Reduce(cfg, foldedA, []core.Event{core.Perceived{Hash: strings.Repeat("e", 64), Size: 16, IsNovel: true}})
	paused := foldEmitted(t, cfg, pSt, pEm)
	if paused.PendingNotice == "" {
		t.Fatal("setup: pending notice not set")
	}
	adv2 := giveAdvice(paused, "t-00000000000000cd", core.LLMRecommendationRest, 0.9, core.LLMReasonLowEnergy)
	stC, emC, _ := core.Reduce(cfg, adv2, []core.Event{core.Tick{Ts: 1500, Dt: 0}})
	// Pending notice pauses the self step; deterministic policy notices the item.
	if _, _, ok := effectRequestIn(emC, "write-journal"); !ok {
		t.Fatalf("paused plan did not fall back to noticing: %+v", emC)
	}
	rejected := false
	for _, ev := range emC {
		if d, ok := ev.(core.PolicyDecision); ok && d.ThinkID == "t-00000000000000cd" && d.Reason == core.PolicyReasonPlanActive && !d.Applied {
			rejected = true
		}
	}
	if !rejected {
		t.Fatalf("new advice during active plan not rejected plan_active: %+v", emC)
	}
	foldedC := foldEmitted(t, cfg, stC, emC)
	if foldedC.Plan == nil || foldedC.Plan.ID != foldedA.Plan.ID {
		t.Fatalf("paused plan changed: %+v", foldedC.Plan)
	}
}

func TestPlanStepRejectionClearsPlanAndPauseWait(t *testing.T) {
	cfg := actionLoopCfg()
	base := planGoalState(t, cfg, "g-learn")
	adv := givePlan(base, testPolicyThinkID, core.LLMRecommendationJournal, 0.8, core.LLMReasonGoalFocus, []string{core.LLMRecommendationJournal}, "")
	st1, em1, _ := core.Reduce(cfg, adv, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	adopted := foldEmitted(t, cfg, st1, em1)
	if adopted.Plan == nil {
		t.Fatal("setup: plan not adopted")
	}
	// No pending notice: journal step rejected no_pending_notice; plan clears.
	st2, em2, _ := core.Reduce(cfg, adopted, []core.Event{core.Tick{Ts: 1500, Dt: 0}})
	dec, _, ok := policyDecisionIn(em2)
	if !ok || dec.Applied || dec.Reason != core.PolicyReasonNoPendingNotice || dec.PlanID != adopted.Plan.ID || dec.StepIndex != 0 {
		t.Fatalf("rejected plan step decision = %+v (ok=%v)", dec, ok)
	}
	cleared := foldEmitted(t, cfg, st2, em2)
	if cleared.Plan != nil {
		t.Fatalf("failed plan step did not clear plan: %+v", cleared.Plan)
	}
	if cleared.LLM.PolicyRejected != 1 {
		t.Fatalf("plan rejection counters = %+v", cleared.LLM)
	}
}

func TestPlanStaleGoalRetiredAndHaltClear(t *testing.T) {
	cfg := actionLoopCfg()
	base := planGoalState(t, cfg, "g-learn")
	activePlan := &core.Plan{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, GoalID: "g-learn",
		Steps: []string{core.LLMRecommendationSelf}, Next: 0, CreatedTick: 1, UpdatedTick: 1,
	}

	// Stale: TickCount - UpdatedTick > PlanMaxAgeTicks.
	stale := base.Clone()
	stale.TickCount = 1 + core.PlanMaxAgeTicks + 1
	stale.Plan = clonePlan(activePlan)
	stale.Plan.CreatedTick = 1
	stale.Plan.UpdatedTick = 1
	_, em, _ := core.Reduce(cfg, stale, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	pc, ok := planClearedIn(em)
	if !ok || pc.Reason != core.PlanClearStale || pc.ID != activePlan.ID {
		t.Fatalf("stale plan clear = %+v (ok=%v) em=%+v", pc, ok, em)
	}
	if _, _, hasPD := policyDecisionIn(em); hasPD {
		t.Fatalf("stale plan emitted PolicyDecision: %+v", em)
	}

	// Fresh at the age limit is not stale: step executes.
	fresh := base.Clone()
	fresh.TickCount = core.PlanMaxAgeTicks // Tick => TickCount == UpdatedTick + PlanMaxAgeTicks
	fresh.Plan = clonePlan(activePlan)
	fresh.Plan.CreatedTick = 1
	fresh.Plan.UpdatedTick = 1
	_, emF, _ := core.Reduce(cfg, fresh, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if _, ok := planClearedIn(emF); ok {
		t.Fatalf("age-limit plan wrongly cleared stale: %+v", emF)
	}
	if dec, _, ok := policyDecisionIn(emF); !ok || !dec.Applied || dec.Action != core.LLMRecommendationSelf {
		t.Fatalf("age-limit plan decision = %+v (ok=%v)", dec, ok)
	}

	// Goal retired: clears the bound plan with goal_retired.
	stG := base.Clone()
	stG.Plan = clonePlan(activePlan)
	stG2, emG, _ := core.Reduce(cfg, stG, []core.Event{core.GoalRetired{ID: "g-learn", Provenance: core.ProvenanceOperator}})
	if pc, ok := planClearedIn(emG); !ok || pc.Reason != core.PlanClearGoalRetired || pc.ID != activePlan.ID {
		t.Fatalf("goal-retired plan clear = %+v (ok=%v)", pc, ok)
	}
	if stG2.Plan != nil {
		t.Fatalf("goal retirement left plan: %+v", stG2.Plan)
	}

	// Retiring an unrelated goal leaves the plan.
	stOther := base.Clone()
	stOther.Plan = clonePlan(activePlan)
	stO2, emO, _ := core.Reduce(cfg, stOther, []core.Event{core.GoalRetired{ID: "g-other", Provenance: core.ProvenanceOperator}})
	if _, ok := planClearedIn(emO); ok || stO2.Plan == nil {
		t.Fatalf("unrelated goal retirement changed plan: %+v", stO2.Plan)
	}

	// Halt clears the plan and emits PlanCleared{halted}.
	stH := base.Clone()
	stH.Plan = clonePlan(activePlan)
	stH2, emH, _ := core.Reduce(cfg, stH, []core.Event{core.Halted{Reason: core.HaltCaps}})
	if pc, ok := planClearedIn(emH); !ok || pc.Reason != core.PlanClearHalted || pc.ID != activePlan.ID {
		t.Fatalf("halt plan clear = %+v (ok=%v)", pc, ok)
	}
	if stH2.Plan != nil {
		t.Fatalf("halt left plan: %+v", stH2.Plan)
	}
}

func TestPlanBodyStepPostInputAndIllegal(t *testing.T) {
	cfg := actionLoopCfg()
	cfg.HabitatEnabled = true
	gen := core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}
	base, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{gen})
	// Seed a den habitat just below the hunger threshold so the plan-adoption
	// tick itself is quiet (habitat Decide idles); the step ticks below raise
	// hunger past the threshold with simulated time. Adopt each one-step plan
	// through the real reducer path (advice -> quiet Tick -> PlanSet) so the
	// tested state is replay-reachable.
	base.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: 0.34, GroveYield: habitat.GroveCap}
	const stepDt = int64(5 * time.Second)
	planStep := func(step string) core.State {
		adv := givePlan(base, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonGoalFocus, []string{step}, "")
		st, em, _ := core.Reduce(cfg, adv, []core.Event{core.Tick{Ts: 500, Dt: 0}})
		adopted := foldEmitted(t, cfg, st, em)
		if adopted.Plan == nil || adopted.Plan.Next != 0 || adopted.Plan.Steps[0] != step {
			t.Fatalf("setup: plan step %q not adopted: %+v", step, adopted.Plan)
		}
		return adopted
	}

	// Applied: plan move at the den executes at the end-of-batch habitat decision.
	stMove := planStep(core.LLMRecommendationMove)
	st1, em1, _ := core.Reduce(cfg, stMove, []core.Event{core.Tick{Ts: 1000, Dt: stepDt}})
	dec, decIdx, ok := policyDecisionIn(em1)
	if !ok || !dec.Applied || dec.Action != core.LLMRecommendationMove || dec.PlanID != stMove.Plan.ID || dec.StepIndex != 0 {
		t.Fatalf("body plan decision = %+v (ok=%v) em=%+v", dec, ok, em1)
	}
	ha, haIdx, ok := habitatActionIn(em1)
	if !ok || ha.Action != habitat.ActionMove || decIdx > haIdx {
		t.Fatalf("body plan action = %+v idx=%d (policy idx=%d) em=%+v", ha, haIdx, decIdx, em1)
	}
	done := foldEmitted(t, cfg, st1, em1)
	if done.Plan != nil {
		t.Fatalf("single-step plan not completed: %+v", done.Plan)
	}
	if done.Habitat == nil || done.Habitat.Place != habitat.PlaceGrove || done.Habitat.Moves != 1 {
		t.Fatalf("body plan habitat = %+v", done.Habitat)
	}

	// Post-input state: plan forage with an input Move in the same batch is
	// legal on the post-input grove state.
	stMix := planStep(core.LLMRecommendationForage)
	stM2, emM2, _ := core.Reduce(cfg, stMix, []core.Event{
		core.Tick{Ts: 1000, Dt: stepDt},
		core.HabitatAction{Action: habitat.ActionMove},
	})
	decM, _, ok := policyDecisionIn(emM2)
	if !ok || !decM.Applied || decM.Action != core.LLMRecommendationForage || decM.StepIndex != 0 {
		t.Fatalf("post-input body plan decision = %+v (ok=%v) em=%+v", decM, ok, emM2)
	}
	if haM, haIdxM, ok := habitatActionIn(emM2); !ok || haM.Action != habitat.ActionForage {
		t.Fatalf("post-input body plan action = %+v idx=%d (ok=%v)", haM, haIdxM, ok)
	}
	doneMix := foldEmitted(t, cfg, stM2, emM2)
	if doneMix.Plan != nil || doneMix.Habitat == nil || doneMix.Habitat.Forages != 1 || doneMix.Habitat.Moves != 1 {
		t.Fatalf("post-input body plan folded = plan=%+v habitat=%+v", doneMix.Plan, doneMix.Habitat)
	}

	// Illegal: plan forage at the den (no input move) → illegal_action, plan clears.
	stIll := planStep(core.LLMRecommendationForage)
	stI2, emI2, _ := core.Reduce(cfg, stIll, []core.Event{core.Tick{Ts: 1000, Dt: stepDt}})
	decI, decIdxI, ok := policyDecisionIn(emI2)
	if !ok || decI.Applied || decI.Reason != core.PolicyReasonIllegalAction || decI.PlanID != stIll.Plan.ID {
		t.Fatalf("illegal body plan decision = %+v (ok=%v)", decI, ok)
	}
	haI, haIdxI, ok := habitatActionIn(emI2)
	if !ok || haI.Action != habitat.ActionMove || decIdxI > haIdxI {
		t.Fatalf("illegal body plan fallback = %+v em=%+v", haI, emI2)
	}
	clearedI := foldEmitted(t, cfg, stI2, emI2)
	if clearedI.Plan != nil {
		t.Fatalf("illegal body step did not clear plan: %+v", clearedI.Plan)
	}
}

func TestPlanSetAndStepFoldValidation(t *testing.T) {
	cfg := actionLoopCfg()
	base := policyState()
	base.LLM = &core.LLMState{
		LastThinkID:        testPolicyThinkID,
		PolicyConsumedID:   testPolicyThinkID,
		LastPolicyProposal: core.LLMRecommendationSelf,
		LastPolicyAction:   core.PolicyActionPlan,
		LastPolicyReason:   core.PolicyReasonOK,
		LastPlan:           []string{core.LLMRecommendationSelf, core.LLMRecommendationWait},
	}
	base.TickCount = 3

	// Valid PlanSet adopts.
	ps := core.PlanSet{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID,
		Steps:       []string{core.LLMRecommendationSelf, core.LLMRecommendationWait},
		CreatedTick: 3,
	}
	before := base.Clone()
	adopted, _, _ := core.Reduce(cfg, base, []core.Event{ps})
	if !reflect.DeepEqual(base, before) {
		t.Fatal("PlanSet fold mutated the input state")
	}
	if adopted.Plan == nil || adopted.Plan.ID != ps.ID || adopted.Plan.Next != 0 || adopted.Plan.CreatedTick != 3 || adopted.Plan.UpdatedTick != 3 || !core.ValidPlan(adopted.Plan) {
		t.Fatalf("adopted plan = %+v", adopted.Plan)
	}
	// Duplicate PlanSet for the same/other id is inert (plan already active).
	dup, _, _ := core.Reduce(cfg, adopted, []core.Event{ps})
	if !reflect.DeepEqual(dup, adopted) {
		t.Fatalf("duplicate PlanSet changed state: %+v", dup.Plan)
	}
	// Invalid/foreign PlanSets are inert.
	invalids := []core.PlanSet{
		{ID: "bad", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationSelf}},
		{ID: "p-0123456789abcdef", ThinkID: "t-0000000000000000", Steps: []string{core.LLMRecommendationSelf}},
		{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: nil},
		{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationAbstain}},
		{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{"bogus"}},
		{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf, core.LLMRecommendationSelf}},
		{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, GoalID: "bad id", Steps: []string{core.LLMRecommendationSelf}},
		// Payload must match the accepted completion (LLM.LastPlan/LastGoalID).
		{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationWait}},
		{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, GoalID: "g-other", Steps: []string{core.LLMRecommendationSelf, core.LLMRecommendationWait}},
	}
	for i, inv := range invalids {
		out, _, _ := core.Reduce(cfg, base, []core.Event{inv})
		if !reflect.DeepEqual(out, base) {
			t.Fatalf("invalid PlanSet %d changed state: %+v", i, out.Plan)
		}
	}
	// A forged PlanSet without the folded plan-adoption decision is inert even
	// when LastThinkID matches and the payload matches.
	noDec := base.Clone()
	noDec.LLM.PolicyConsumedID = ""
	noDec.LLM.LastPolicyAction = ""
	noDec.LLM.LastPolicyReason = ""
	out, _, _ := core.Reduce(cfg, noDec, []core.Event{ps})
	if out.Plan != nil {
		t.Fatalf("PlanSet adopted without applied plan decision: %+v", out.Plan)
	}
	wrongAction := base.Clone()
	wrongAction.LLM.LastPolicyAction = core.LLMRecommendationSelf
	if out, _, _ := core.Reduce(cfg, wrongAction, []core.Event{ps}); out.Plan != nil {
		t.Fatalf("PlanSet adopted with non-plan last decision: %+v", out.Plan)
	}

	// Step PolicyDecision fold: applied advances; mismatched step/id inert.
	step0 := core.PolicyDecision{
		ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf,
		Action: core.LLMRecommendationSelf, Effect: "write-journal",
		Applied: true, Reason: core.PolicyReasonOK,
		PlanID: ps.ID, StepIndex: 0,
	}
	wrongStep := step0
	wrongStep.StepIndex = 1
	if out, _, _ := core.Reduce(cfg, adopted, []core.Event{wrongStep}); !reflect.DeepEqual(out, adopted) {
		t.Fatalf("wrong-step PolicyDecision changed state: %+v", out.Plan)
	}
	wrongPlan := step0
	wrongPlan.PlanID = "p-0000000000000000"
	if out, _, _ := core.Reduce(cfg, adopted, []core.Event{wrongPlan}); !reflect.DeepEqual(out, adopted) {
		t.Fatalf("wrong-plan PolicyDecision changed state: %+v", out.Plan)
	}
	// Rejected step PolicyDecision clears the plan.
	rejectedStep := core.PolicyDecision{
		ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf,
		Applied: false, Reason: core.PolicyReasonIllegalAction,
		PlanID: ps.ID, StepIndex: 0,
	}
	afterReject, _, _ := core.Reduce(cfg, adopted, []core.Event{rejectedStep})
	if afterReject.Plan != nil {
		t.Fatalf("rejected step did not clear plan: %+v", afterReject.Plan)
	}
	if afterReject.LLM.PolicyRejected != 1 || afterReject.LLM.PolicyApplied != 0 {
		t.Fatalf("rejected step counters = %+v", afterReject.LLM)
	}

	// Applied step 0 advances Next to 1; duplicate step 0 is inert.
	after0, _, _ := core.Reduce(cfg, adopted, []core.Event{step0})
	if after0.Plan == nil || after0.Plan.Next != 1 || after0.LLM.PolicyApplied != 1 {
		t.Fatalf("after step 0 = plan %+v llm %+v", after0.Plan, after0.LLM)
	}
	if dup0, _, _ := core.Reduce(cfg, after0, []core.Event{step0}); !reflect.DeepEqual(dup0, after0) {
		t.Fatalf("duplicate step 0 changed state: %+v", dup0.Plan)
	}
	// Applied last step clears the plan.
	step1 := core.PolicyDecision{
		ThinkID: testPolicyThinkID, Proposal: core.PolicyActionWait, Action: core.PolicyActionWait,
		Applied: true, Reason: core.PolicyReasonOK, PlanID: ps.ID, StepIndex: 1,
	}
	after1, _, _ := core.Reduce(cfg, after0, []core.Event{step1})
	if after1.Plan != nil || after1.LLM.PolicyApplied != 2 {
		t.Fatalf("after final step = plan %+v llm %+v", after1.Plan, after1.LLM)
	}

	// PlanCleared: matching id clears; wrong id / invalid reason inert.
	cleared, _, _ := core.Reduce(cfg, adopted, []core.Event{core.PlanCleared{ID: ps.ID, Reason: core.PlanClearHalted}})
	if cleared.Plan != nil {
		t.Fatalf("PlanCleared did not clear: %+v", cleared.Plan)
	}
	for _, ev := range []core.PlanCleared{
		{ID: "p-0000000000000000", Reason: core.PlanClearHalted},
		{ID: ps.ID, Reason: "bogus"},
		{ID: "bad", Reason: core.PlanClearHalted},
	} {
		if out, _, _ := core.Reduce(cfg, adopted, []core.Event{ev}); !reflect.DeepEqual(out, adopted) {
			t.Fatalf("invalid PlanCleared %+v changed state", ev)
		}
	}

	// Extended PolicyDecision validity matrix for effect/plan fields.
	invalidsD := []core.PolicyDecision{
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Applied: true, Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-message", Applied: true, Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationJournal, Action: core.LLMRecommendationJournal, Applied: true, Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: false, Reason: core.PolicyReasonLowConfidence, Effect: "write-journal"},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.PolicyActionPlan, PlanID: "p-0123456789abcdef", Applied: true, Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: "bad", StepIndex: 0},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationWait, Effect: "", Applied: true, Reason: core.PolicyReasonOK, PlanID: "p-0123456789abcdef", StepIndex: 0},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK, PlanID: "p-0123456789abcdef", StepIndex: -1},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Effect: "bogus", Applied: true, Reason: core.PolicyReasonOK},
	}
	for i, inv := range invalidsD {
		out, _, _ := core.Reduce(cfg, base, []core.Event{inv})
		if !reflect.DeepEqual(out, base) {
			t.Fatalf("invalid effect/plan PolicyDecision %d changed state: %+v", i, out.LLM)
		}
	}
}

func TestPlanCloneAndJSONOmit(t *testing.T) {
	cfg := actionLoopCfg()
	st := planGoalState(t, cfg, "g-learn")
	st.Plan = &core.Plan{
		ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, GoalID: "g-learn",
		Steps: []string{core.LLMRecommendationSelf, core.LLMRecommendationWait}, Next: 1,
		CreatedTick: 1, UpdatedTick: 2,
	}
	st.LLM = &core.LLMState{LastPlan: []string{core.LLMRecommendationSelf}}
	clone := st.Clone()
	if clone.Plan == nil || clone.Plan == st.Plan {
		t.Fatal("Clone did not deep-copy Plan")
	}
	clone.Plan.Steps[0] = core.LLMRecommendationRest
	clone.LLM.LastPlan[0] = core.LLMRecommendationRest
	if st.Plan.Steps[0] != core.LLMRecommendationSelf || st.LLM.LastPlan[0] != core.LLMRecommendationSelf {
		t.Fatal("mutating cloned plan/LastPlan mutated original")
	}
	if !core.ValidPlan(st.Plan) {
		t.Fatalf("valid plan rejected: %+v", st.Plan)
	}
	if core.ValidPlan(&core.Plan{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationSelf}, Next: 1, CreatedTick: 1, UpdatedTick: 1}) {
		t.Fatal("out-of-range Next accepted")
	}
	if core.ValidPlan(&core.Plan{ID: "p-0123456789abcdef", ThinkID: testPolicyThinkID, Steps: []string{core.LLMRecommendationSelf}, Next: 0, CreatedTick: 2, UpdatedTick: 1}) {
		t.Fatal("UpdatedTick < CreatedTick accepted")
	}
	plain, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-plain", SoftIdentity: "curious"}})
	if plain.Plan != nil || plain.LLM != nil {
		t.Fatalf("fresh state has plan/llm: %+v", plain)
	}
}
