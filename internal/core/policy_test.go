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

const testPolicyThinkID = "t-0123456789abcdef"

func actionLoopCfg() config.Config {
	cfg := llmCfg()
	cfg.LLMActionLoop = true
	return cfg
}

func policyState() core.State {
	st := core.NewState()
	st.OrganismID = "buddy-policy"
	return st
}

// foldEmitted applies a Reduce emitted pass (as Session.Preview/replay does)
// so PolicyDecision state folds are reflected.
func foldEmitted(t *testing.T, cfg config.Config, st core.State, em []core.Event) core.State {
	t.Helper()
	if len(em) == 0 {
		return st
	}
	out, _, _ := core.Reduce(cfg, st, em)
	return out
}

// giveAdvice mirrors the state left behind by an accepted ThinkCompleted fold:
// a completed id whose advice has not yet been consumed by the policy engine.
func giveAdvice(st core.State, id, proposal string, conf float64, reason string) core.State {
	if st.LLM == nil {
		st.LLM = &core.LLMState{}
	}
	st.LLM.LastThinkID = id
	st.LLM.LastRecommendation = proposal
	st.LLM.LastConfidence = conf
	st.LLM.LastReason = reason
	st.LLM.LastResultTick = st.TickCount
	st.LLM.Pending = false
	st.LLM.PendingID = ""
	return st
}

func policyDecisionIn(evs []core.Event) (core.PolicyDecision, int, bool) {
	for i, ev := range evs {
		if d, ok := ev.(core.PolicyDecision); ok {
			return d, i, true
		}
	}
	return core.PolicyDecision{}, -1, false
}

func effectRequestIn(evs []core.Event, typ string) (core.EffectRequested, int, bool) {
	for i, ev := range evs {
		if e, ok := ev.(core.EffectRequested); ok && e.Type == typ {
			return e, i, true
		}
	}
	return core.EffectRequested{}, -1, false
}

func habitatActionIn(evs []core.Event) (core.HabitatAction, int, bool) {
	for i, ev := range evs {
		if h, ok := ev.(core.HabitatAction); ok {
			return h, i, true
		}
	}
	return core.HabitatAction{}, -1, false
}

func TestPolicyDisabledKeepsAdviceAdvisory(t *testing.T) {
	cfg := llmCfg() // action loop off
	st := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.9, core.LLMReasonIdleAlignment)
	st1, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if _, _, ok := policyDecisionIn(em); ok {
		t.Fatalf("advisory organism emitted PolicyDecision: %+v", em)
	}
	if len(effs) != 0 {
		t.Fatalf("advisory organism acted on advice: %+v", effs)
	}
	if st1.LLM == nil || st1.LLM.PolicyConsumedID != "" || st1.LLM.PolicyApplied != 0 || st1.LLM.PolicyRejected != 0 {
		t.Fatalf("advisory organism mutated policy state: %+v", st1.LLM)
	}
	if st1.LastAction != core.ActionIdle {
		t.Fatalf("advisory self advice changed LastAction: %v", st1.LastAction)
	}
	// Even with body advice + habitat enabled, advisory mode never steers.
	hcfg := llmCfg()
	hcfg.HabitatEnabled = true
	hst, _, _ := core.Reduce(hcfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}})
	hst = giveAdvice(hst, testPolicyThinkID, core.LLMRecommendationForage, 0.9, core.LLMReasonHunger)
	_, hEm, _ := core.Reduce(hcfg, hst, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if _, _, ok := policyDecisionIn(hEm); ok {
		t.Fatalf("advisory habitat organism emitted PolicyDecision: %+v", hEm)
	}
}

func TestPolicySelfAppliedBeforeIdleWindow(t *testing.T) {
	cfg := actionLoopCfg()
	st := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonIdleAlignment)
	before := st.Clone()
	st1, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if !reflect.DeepEqual(before, st) {
		t.Fatal("policy reduced mutated the input state (COW violation)")
	}
	dec, decIdx, ok := policyDecisionIn(em)
	if !ok {
		t.Fatalf("no PolicyDecision emitted: %+v", em)
	}
	if dec.ThinkID != testPolicyThinkID || dec.Proposal != core.LLMRecommendationSelf ||
		dec.Action != core.LLMRecommendationSelf || !dec.Applied || dec.Reason != core.PolicyReasonOK {
		t.Fatalf("decision = %+v", dec)
	}
	req, reqIdx, ok := effectRequestIn(em, "write-journal")
	if !ok || req.KindName != "self" {
		t.Fatalf("self request missing: %+v (effects=%+v)", em, effs)
	}
	if decIdx > reqIdx {
		t.Fatalf("PolicyDecision (%d) must precede its governed request (%d): %+v", decIdx, reqIdx, em)
	}
	if len(effs) != 1 || effs[0].ID != req.ID {
		t.Fatalf("effects = %+v, want self request %s", effs, req.ID)
	}
	if st1.LastAction != core.ActionSelf {
		t.Fatalf("LastAction = %v, want self", st1.LastAction)
	}
	folded, _, _ := core.Reduce(cfg, st1, em)
	if folded.LLM == nil || folded.LLM.PolicyConsumedID != testPolicyThinkID || folded.LLM.PolicyApplied != 1 ||
		folded.LLM.PolicyRejected != 0 || folded.LLM.LastPolicyProposal != core.LLMRecommendationSelf ||
		folded.LLM.LastPolicyAction != core.LLMRecommendationSelf || folded.LLM.LastPolicyReason != core.PolicyReasonOK {
		t.Fatalf("policy state = %+v", folded.LLM)
	}
	if !folded.CommitmentActive || folded.CommitmentAction != core.ActionSelf || folded.CommitmentTarget != "self" {
		t.Fatalf("policy self commitment not folded: %+v", folded)
	}
	// Advice is consumed exactly once: the next quiet tick does not re-apply it.
	_, em2, effs2 := core.Reduce(cfg, folded, []core.Event{core.Tick{Ts: 1500, Dt: 0}})
	if _, _, again := policyDecisionIn(em2); again {
		t.Fatalf("consumed advice re-decided on next tick: %+v", em2)
	}
	if len(effs2) != 0 {
		t.Fatalf("consumed advice re-emitted effect: %+v", effs2)
	}
}

func TestPolicyNoticedAppliedAndRejected(t *testing.T) {
	cfg := actionLoopCfg()
	hash := strings.Repeat("a", 64)

	// Legal: a pending notice exists and the model chooses noticed.
	st := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationNoticed, 0.9, core.LLMReasonNoveltyPending)
	st.PendingNotice = hash
	st1, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec, decIdx, ok := policyDecisionIn(em)
	if !ok || !dec.Applied || dec.Action != core.LLMRecommendationNoticed || dec.Reason != core.PolicyReasonOK {
		t.Fatalf("noticed decision = %+v (ok=%v)", dec, ok)
	}
	req, reqIdx, ok := effectRequestIn(em, "write-journal")
	if !ok || req.KindName != "noticed" {
		t.Fatalf("noticed request missing: %+v", em)
	}
	if decIdx > reqIdx {
		t.Fatalf("PolicyDecision (%d) after noticed request (%d)", decIdx, reqIdx)
	}
	if st1.PendingNotice != "" || st1.LastAction != core.ActionNoticed || len(effs) != 1 {
		t.Fatalf("noticed state = notice=%q action=%v effects=%+v", st1.PendingNotice, st1.LastAction, effs)
	}

	// Rejected: noticed proposal without a pending notice falls back to idle.
	st2 := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationNoticed, 0.9, core.LLMReasonNoveltyPending)
	out, em2, effs2 := core.Reduce(cfg, st2, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec2, _, ok := policyDecisionIn(em2)
	if !ok || dec2.Applied || dec2.Action != "" || dec2.Reason != core.PolicyReasonNoPendingNotice {
		t.Fatalf("noticed rejection = %+v (ok=%v)", dec2, ok)
	}
	if len(effs2) != 0 || out.LastAction != core.ActionIdle {
		t.Fatalf("noticed rejection fallback acted: effects=%+v action=%v", effs2, out.LastAction)
	}
	foldedOut := foldEmitted(t, cfg, out, em2)
	if foldedOut.LLM == nil || foldedOut.LLM.PolicyRejected != 1 || foldedOut.LLM.PolicyApplied != 0 {
		t.Fatalf("rejection counters = %+v", foldedOut.LLM)
	}
}

func TestPolicySelfRejectedWhenNoticePending(t *testing.T) {
	cfg := actionLoopCfg()
	hash := strings.Repeat("b", 64)
	st := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.9, core.LLMReasonIdleAlignment)
	st.PendingNotice = hash
	_, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec, decIdx, ok := policyDecisionIn(em)
	if !ok || dec.Applied || dec.Reason != core.PolicyReasonNoticePending {
		t.Fatalf("self-with-notice decision = %+v (ok=%v)", dec, ok)
	}
	req, reqIdx, ok := effectRequestIn(em, "write-journal")
	if !ok || req.KindName != "noticed" {
		t.Fatalf("fallback did not notice pending item: %+v (effects=%+v)", em, effs)
	}
	if decIdx > reqIdx {
		t.Fatalf("PolicyDecision (%d) after fallback request (%d)", decIdx, reqIdx)
	}
}

func TestPolicyWaitPreservesPendingNoticeAndAbstainFallsBack(t *testing.T) {
	cfg := actionLoopCfg()
	hash := strings.Repeat("c", 64)

	// wait: applied intentional idle; pending notice preserved, no effect.
	st := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationWait, 0.7, core.LLMReasonOther)
	st.PendingNotice = hash
	out, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec, _, ok := policyDecisionIn(em)
	if !ok || !dec.Applied || dec.Action != core.PolicyActionWait || dec.Reason != core.PolicyReasonOK {
		t.Fatalf("wait decision = %+v (ok=%v)", dec, ok)
	}
	if len(effs) != 0 {
		t.Fatalf("wait tick emitted effects: %+v", effs)
	}
	if out.PendingNotice != hash || out.LastAction != core.ActionIdle {
		t.Fatalf("wait state = notice=%q action=%v", out.PendingNotice, out.LastAction)
	}
	if foldedOut := foldEmitted(t, cfg, out, em); foldedOut.LLM == nil || foldedOut.LLM.PolicyApplied != 1 {
		t.Fatalf("wait counters = %+v", foldedOut.LLM)
	}

	// abstain: not applied; deterministic policy runs (notices the pending item).
	st2 := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationAbstain, 0.1, core.LLMReasonOther)
	st2.PendingNotice = hash
	_, em2, effs2 := core.Reduce(cfg, st2, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec2, decIdx, ok := policyDecisionIn(em2)
	if !ok || dec2.Applied || dec2.Action != "" || dec2.Reason != core.PolicyReasonAbstained {
		t.Fatalf("abstain decision = %+v (ok=%v)", dec2, ok)
	}
	req, reqIdx, ok := effectRequestIn(em2, "write-journal")
	if !ok || req.KindName != "noticed" || decIdx > reqIdx || len(effs2) != 1 {
		t.Fatalf("abstain fallback = em=%+v effects=%+v", em2, effs2)
	}
}

func TestPolicyRestEntersSleepLikeEnergy(t *testing.T) {
	cfg := actionLoopCfg()
	st := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationRest, 0.85, core.LLMReasonLowEnergy)
	st1, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec, decIdx, ok := policyDecisionIn(em)
	if !ok || !dec.Applied || dec.Action != core.LLMRecommendationRest || dec.Reason != core.PolicyReasonOK {
		t.Fatalf("rest decision = %+v (ok=%v)", dec, ok)
	}
	sleptIdx := -1
	for i, ev := range em {
		if _, isSlept := ev.(core.Slept); isSlept {
			sleptIdx = i
		}
	}
	if sleptIdx < 0 || decIdx > sleptIdx {
		t.Fatalf("Slept missing or PolicyDecision after it: em=%+v", em)
	}
	if len(effs) != 0 {
		t.Fatalf("rest emitted effects: %+v", effs)
	}
	if st1.Mode != core.ModeAsleep || st1.SleepCount != 1 || st1.LastAction != core.ActionSleep ||
		st1.NextDreamS != cfg.DreamEveryS || st1.AsleepSeconds != 0 {
		t.Fatalf("rest state = mode=%v sleeps=%d action=%v nextDream=%.2f asleep=%.2f",
			st1.Mode, st1.SleepCount, st1.LastAction, st1.NextDreamS, st1.AsleepSeconds)
	}
	folded, _, _ := core.Reduce(cfg, st1, em)
	if folded.Mode != core.ModeAsleep || folded.Stage != core.StageAsleepResting {
		t.Fatalf("rest folded state = mode=%v stage=%q", folded.Mode, folded.Stage)
	}

	// Rest is not consumed or applied while asleep; after wake the advice is stale.
	asleep, _, _ := core.Reduce(cfg, giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationRest, 0.9, core.LLMReasonLowEnergy), []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if asleep.Mode != core.ModeAsleep {
		t.Fatal("setup: first rest tick did not sleep")
	}
	sleepAdv := giveAdvice(policyState(), "t-00000000000000aa", core.LLMRecommendationRest, 0.9, core.LLMReasonLowEnergy)
	sleepAdv.Mode = core.ModeAsleep
	sleepAdv.Energy.Deficit = 0.5
	asleepOut, asleepEm, _ := core.Reduce(cfg, sleepAdv, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if _, _, ok := policyDecisionIn(asleepEm); ok {
		t.Fatalf("asleep tick consumed policy advice: %+v", asleepEm)
	}
	if asleepOut.LLM == nil || asleepOut.LLM.PolicyConsumedID != "" {
		t.Fatalf("asleep tick consumed advice state: %+v", asleepOut.LLM)
	}
}

func TestPolicyConfidenceAndStaleGates(t *testing.T) {
	cfg := actionLoopCfg()

	low := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.49, core.LLMReasonIdleAlignment)
	out, em, effs := core.Reduce(cfg, low, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec, _, ok := policyDecisionIn(em)
	if !ok || dec.Applied || dec.Reason != core.PolicyReasonLowConfidence || dec.Action != "" {
		t.Fatalf("low-confidence decision = %+v (ok=%v)", dec, ok)
	}
	foldedLow := foldEmitted(t, cfg, out, em)
	if len(effs) != 0 || foldedLow.LLM.PolicyRejected != 1 {
		t.Fatalf("low-confidence fallback acted: effects=%+v llm=%+v", effs, foldedLow.LLM)
	}

	// The confidence floor is inclusive.
	edge := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, core.PolicyMinConfidence, core.LLMReasonIdleAlignment)
	_, emEdge, effsEdge := core.Reduce(cfg, edge, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if dec, _, ok := policyDecisionIn(emEdge); !ok || !dec.Applied || len(effsEdge) != 1 {
		t.Fatalf("floor-confidence decision = %+v effects=%+v", dec, effsEdge)
	}

	// Abstain is honored regardless of low confidence.
	abstain := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationAbstain, 0.1, core.LLMReasonOther)
	_, emAbs, _ := core.Reduce(cfg, abstain, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if dec, _, ok := policyDecisionIn(emAbs); !ok || dec.Reason != core.PolicyReasonAbstained {
		t.Fatalf("low-confidence abstain decision = %+v", dec)
	}

	// Stale: advice completed at TickCount 0; after 5 more ticks it is too old.
	stale := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.9, core.LLMReasonIdleAlignment)
	stale.Mode = core.ModeAsleep
	stale.Energy.Deficit = 0.5
	for i := 0; i < 5; i++ {
		stale, _, _ = core.Reduce(cfg, stale, []core.Event{core.Tick{Ts: int64(1000 + i), Dt: 0}})
	}
	if stale.TickCount != 5 {
		t.Fatalf("setup TickCount = %d", stale.TickCount)
	}
	stale1, staleEm, staleEffs := core.Reduce(cfg, stale, []core.Event{
		core.Wake{Cause: core.CauseScheduled},
		core.Tick{Ts: 2000, Dt: 0},
	})
	decS, _, ok := policyDecisionIn(staleEm)
	foldedStale := foldEmitted(t, cfg, stale1, staleEm)
	if !ok || decS.Applied || decS.Reason != core.PolicyReasonStale || foldedStale.LLM.PolicyRejected != 1 {
		t.Fatalf("stale decision = %+v (ok=%v) llm=%+v", decS, ok, foldedStale.LLM)
	}
	if len(staleEffs) != 0 {
		t.Fatalf("stale fallback acted: %+v", staleEffs)
	}

	// Fresh at exactly the age limit: 3 asleep ticks + wake tick => delta 4.
	fresh := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationSelf, 0.9, core.LLMReasonIdleAlignment)
	fresh.Mode = core.ModeAsleep
	fresh.Energy.Deficit = 0.5
	for i := 0; i < 3; i++ {
		fresh, _, _ = core.Reduce(cfg, fresh, []core.Event{core.Tick{Ts: int64(1000 + i), Dt: 0}})
	}
	_, freshEm, freshEffs := core.Reduce(cfg, fresh, []core.Event{
		core.Wake{Cause: core.CauseScheduled},
		core.Tick{Ts: 2000, Dt: 0},
	})
	if decF, _, ok := policyDecisionIn(freshEm); !ok || !decF.Applied || len(freshEffs) != 1 {
		t.Fatalf("age-limit advice decision = %+v effects=%+v", decF, freshEffs)
	}
}

func TestPolicyFullLogReplayMultiTickBatches(t *testing.T) {
	cfg := actionLoopCfg()
	genSt, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-multi", SoftIdentity: "curious"}})
	base := giveAdvice(genSt, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonIdleAlignment)
	tick1 := core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}
	tick2 := core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)}

	// Live grouping: one Tick per batch, emitted records folded after each Tick.
	live := base
	logEvs := make([]core.Event, 0, 8)
	for _, tk := range []core.Tick{tick1, tick2} {
		next, em, _ := core.Reduce(cfg, live, []core.Event{tk})
		live = foldEmitted(t, cfg, next, em)
		logEvs = append(logEvs, tk)
		logEvs = append(logEvs, em...)
	}
	if live.LLM == nil || live.LLM.PolicyApplied != 1 {
		t.Fatalf("live policy state = %+v", live.LLM)
	}
	// Full-log replay: the same records folded in one Reduce call.
	replayed, _, _ := core.Reduce(cfg, base, logEvs)
	if !reflect.DeepEqual(replayed.LLM, live.LLM) {
		t.Fatalf("multi-tick replay LLM diverged:\nlive=%+v\nreplay=%+v", live.LLM, replayed.LLM)
	}
	if replayed.LastAction != live.LastAction || replayed.JournalCount != live.JournalCount ||
		replayed.CommitmentActive != live.CommitmentActive {
		t.Fatalf("multi-tick replay state diverged:\nlive action=%v journals=%d commit=%v\nreplay action=%v journals=%d commit=%v",
			live.LastAction, live.JournalCount, live.CommitmentActive,
			replayed.LastAction, replayed.JournalCount, replayed.CommitmentActive)
	}
}

func TestPolicyFullLogReplayIndependentOfBatchBoundaries(t *testing.T) {
	cfg := actionLoopCfg()
	cfg.HabitatEnabled = true
	genSt, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}})
	adv := giveAdvice(genSt, testPolicyThinkID, core.LLMRecommendationMove, 0.8, core.LLMReasonHunger)

	// Live grouping: Tick+emitted fold as two Reduce calls.
	st1, em1, _ := core.Reduce(cfg, adv, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	live, _, _ := core.Reduce(cfg, st1, em1)
	if live.LLM == nil || live.LLM.PolicyApplied != 1 {
		t.Fatalf("live policy state = %+v", live.LLM)
	}
	// Full-log replay: the same logged stream folded in one Reduce call.
	all := append([]core.Event{core.Tick{Ts: 1000, Dt: 0}}, em1...)
	replayed, _, _ := core.Reduce(cfg, adv, all)
	if !reflect.DeepEqual(replayed.Habitat, live.Habitat) {
		t.Fatalf("replay habitat diverged:\nlive=%+v\nreplay=%+v", live.Habitat, replayed.Habitat)
	}
	if !reflect.DeepEqual(replayed.LLM, live.LLM) {
		t.Fatalf("replay LLM diverged:\nlive=%+v\nreplay=%+v", live.LLM, replayed.LLM)
	}

	// Non-body advice has the same property (self + emitted decision/request).
	advSelf := giveAdvice(genSt, testPolicyThinkID, core.LLMRecommendationSelf, 0.8, core.LLMReasonIdleAlignment)
	stS, emS, _ := core.Reduce(cfg, advSelf, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	liveS, _, _ := core.Reduce(cfg, stS, emS)
	replayedS, _, _ := core.Reduce(cfg, advSelf, append([]core.Event{core.Tick{Ts: 1000, Dt: 0}}, emS...))
	if !reflect.DeepEqual(replayedS.LLM, liveS.LLM) {
		t.Fatalf("non-body replay LLM diverged:\nlive=%+v\nreplay=%+v", liveS.LLM, replayedS.LLM)
	}
}

func TestPolicyDecisionFoldValidation(t *testing.T) {
	cfg := actionLoopCfg()
	base := policyState()
	base.LLM = &core.LLMState{LastThinkID: testPolicyThinkID}
	valid := core.PolicyDecision{
		ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf,
		Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK,
	}
	before := base.Clone()
	after, _, _ := core.Reduce(cfg, base, []core.Event{valid})
	if !reflect.DeepEqual(base, before) {
		t.Fatal("folding PolicyDecision mutated the input state")
	}
	if after.LLM == nil || after.LLM.PolicyConsumedID != testPolicyThinkID || after.LLM.PolicyApplied != 1 ||
		after.LLM.PolicyRejected != 0 || after.LLM.LastPolicyProposal != core.LLMRecommendationSelf ||
		after.LLM.LastPolicyAction != core.LLMRecommendationSelf || after.LLM.LastPolicyReason != core.PolicyReasonOK {
		t.Fatalf("valid PolicyDecision fold = %+v", after.LLM)
	}
	// Duplicate for the same think id is idempotent.
	dup, _, _ := core.Reduce(cfg, after, []core.Event{valid})
	if !reflect.DeepEqual(dup, after) {
		t.Fatalf("duplicate PolicyDecision changed state: %+v", dup.LLM)
	}
	// Non-current think id is ignored.
	foreign, _, _ := core.Reduce(cfg, base, []core.Event{core.PolicyDecision{
		ThinkID: "t-0000000000000000", Proposal: core.LLMRecommendationSelf,
		Action: core.LLMRecommendationSelf, Effect: "write-journal", Applied: true, Reason: core.PolicyReasonOK,
	}})
	if !reflect.DeepEqual(foreign, base) {
		t.Fatalf("foreign PolicyDecision changed state: %+v", foreign.LLM)
	}
	// Invalid field combinations are inert.
	invalids := []core.PolicyDecision{
		{ThinkID: "bad", Proposal: core.LLMRecommendationSelf, Applied: true, Action: core.LLMRecommendationSelf, Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: "bogus", Applied: true, Action: core.LLMRecommendationSelf, Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: true, Action: core.LLMRecommendationSelf, Reason: core.PolicyReasonStale},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: true, Action: "", Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: true, Action: core.LLMRecommendationAbstain, Reason: core.PolicyReasonOK},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: false, Action: core.LLMRecommendationSelf, Reason: core.PolicyReasonLowConfidence},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: false, Action: "", Reason: "bogus"},
		{ThinkID: testPolicyThinkID, Proposal: core.LLMRecommendationSelf, Applied: false, Action: core.PolicyActionWait, Reason: core.PolicyReasonOK},
	}
	for i, inv := range invalids {
		out, _, _ := core.Reduce(cfg, base, []core.Event{inv})
		if !reflect.DeepEqual(out, base) {
			t.Fatalf("invalid PolicyDecision %d changed state: %+v", i, out.LLM)
		}
	}
	// No LLM state yet: inert.
	noLLM := policyState()
	out, _, _ := core.Reduce(cfg, noLLM, []core.Event{valid})
	if !reflect.DeepEqual(out, noLLM) {
		t.Fatalf("PolicyDecision without LLM state changed state: %+v", out.LLM)
	}
}

func TestPolicyBodyActionsAppliedRejectedAndPostInput(t *testing.T) {
	baseCfg := actionLoopCfg()
	baseCfg.HabitatEnabled = true
	gen := core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}

	habitatState := func(t *testing.T) core.State {
		t.Helper()
		st, _, _ := core.Reduce(baseCfg, core.NewState(), []core.Event{gen})
		if st.Habitat == nil || st.Habitat.Place != habitat.PlaceDen {
			t.Fatalf("setup habitat = %+v", st.Habitat)
		}
		return st
	}

	// Applied: move at the den.
	st := giveAdvice(habitatState(t), testPolicyThinkID, core.LLMRecommendationMove, 0.8, core.LLMReasonHunger)
	st1, em, _ := core.Reduce(baseCfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	dec, decIdx, ok := policyDecisionIn(em)
	if !ok || !dec.Applied || dec.Action != core.LLMRecommendationMove || dec.Reason != core.PolicyReasonOK {
		t.Fatalf("body move decision = %+v (ok=%v)", dec, ok)
	}
	ha, haIdx, ok := habitatActionIn(em)
	if !ok || ha.Action != habitat.ActionMove {
		t.Fatalf("body move action = %+v (ok=%v) em=%+v", ha, ok, em)
	}
	if decIdx > haIdx {
		t.Fatalf("PolicyDecision (%d) must precede HabitatAction (%d)", decIdx, haIdx)
	}
	folded, _, _ := core.Reduce(baseCfg, st1, em)
	if folded.Habitat == nil || folded.Habitat.Place != habitat.PlaceGrove || folded.Habitat.Moves != 1 {
		t.Fatalf("folded habitat = %+v", folded.Habitat)
	}

	// Rejected illegal_from_current_state: forage at the den; fallback Decide moves.
	stF := giveAdvice(habitatState(t), testPolicyThinkID, core.LLMRecommendationForage, 0.8, core.LLMReasonHunger)
	stF1, emF, _ := core.Reduce(baseCfg, stF, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decF, decIdxF, ok := policyDecisionIn(emF)
	if !ok || decF.Applied || decF.Reason != core.PolicyReasonIllegalAction || decF.Action != "" {
		t.Fatalf("illegal forage decision = %+v (ok=%v)", decF, ok)
	}
	haF, haIdxF, ok := habitatActionIn(emF)
	if !ok || haF.Action != habitat.ActionMove || decIdxF > haIdxF {
		t.Fatalf("fallback body decision = %+v idx=%d (policy idx=%d) em=%+v", haF, haIdxF, decIdxF, emF)
	}
	foldedF, _, _ := core.Reduce(baseCfg, stF1, emF)
	if foldedF.Habitat == nil || foldedF.Habitat.Place != habitat.PlaceGrove || foldedF.Habitat.Moves != 1 {
		t.Fatalf("fallback folded habitat = %+v", foldedF.Habitat)
	}

	// Illegal at end due to a later input HabitatAction: proposal forage is
	// legal on the post-input grove state even though the tick-time state was den.
	stMix := giveAdvice(habitatState(t), testPolicyThinkID, core.LLMRecommendationForage, 0.8, core.LLMReasonHunger)
	stMix1, emMix, _ := core.Reduce(baseCfg, stMix, []core.Event{
		core.Tick{Ts: 1000, Dt: 0},
		core.HabitatAction{Action: habitat.ActionMove},
	})
	decMix, _, ok := policyDecisionIn(emMix)
	if !ok || !decMix.Applied || decMix.Action != core.LLMRecommendationForage {
		t.Fatalf("mixed-batch forage decision = %+v (ok=%v)", decMix, ok)
	}
	haMix, _, ok := habitatActionIn(emMix)
	if !ok || haMix.Action != habitat.ActionForage {
		t.Fatalf("mixed-batch emitted action = %+v (ok=%v) em=%+v", haMix, ok, emMix)
	}
	foldedMix, _, _ := core.Reduce(baseCfg, stMix1, emMix)
	if foldedMix.Habitat == nil || foldedMix.Habitat.Place != habitat.PlaceGrove || foldedMix.Habitat.Forages != 1 {
		t.Fatalf("mixed-batch folded habitat = %+v", foldedMix.Habitat)
	}

	// Applied eat: carrying at the den.
	stEat := habitatState(t)
	stEat.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: 0.8, Carrying: 1, GroveYield: habitat.GroveCap}
	stEat = giveAdvice(stEat, testPolicyThinkID, core.LLMRecommendationEat, 0.8, core.LLMReasonHunger)
	stEat1, emEat, _ := core.Reduce(baseCfg, stEat, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decEat, _, ok := policyDecisionIn(emEat)
	if !ok || !decEat.Applied || decEat.Action != core.LLMRecommendationEat {
		t.Fatalf("eat decision = %+v (ok=%v)", decEat, ok)
	}
	foldedEat, _, _ := core.Reduce(baseCfg, stEat1, emEat)
	if foldedEat.Habitat == nil || foldedEat.Habitat.Eats != 1 || foldedEat.Habitat.Carrying != 0 {
		t.Fatalf("folded eat habitat = %+v", foldedEat.Habitat)
	}

	// Habitat disabled: body proposal rejected with habitat_disabled.
	noHab := actionLoopCfg()
	stNo := giveAdvice(policyState(), testPolicyThinkID, core.LLMRecommendationMove, 0.8, core.LLMReasonHunger)
	_, emNo, effsNo := core.Reduce(noHab, stNo, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decNo, _, ok := policyDecisionIn(emNo)
	if !ok || decNo.Applied || decNo.Reason != core.PolicyReasonHabitatDisabled {
		t.Fatalf("habitat-disabled decision = %+v (ok=%v)", decNo, ok)
	}
	if len(effsNo) != 0 {
		t.Fatalf("habitat-disabled body proposal acted: %+v", effsNo)
	}

	// Busy: pending notice takes priority over the body loop.
	stBusy := giveAdvice(habitatState(t), testPolicyThinkID, core.LLMRecommendationMove, 0.8, core.LLMReasonHunger)
	stBusy.PendingNotice = strings.Repeat("d", 64)
	_, emBusy, effsBusy := core.Reduce(baseCfg, stBusy, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	decBusy, decIdxBusy, ok := policyDecisionIn(emBusy)
	if !ok || decBusy.Applied || decBusy.Reason != core.PolicyReasonBusy {
		t.Fatalf("busy body decision = %+v (ok=%v)", decBusy, ok)
	}
	reqBusy, reqIdxBusy, ok := effectRequestIn(emBusy, "write-journal")
	if !ok || reqBusy.KindName != "noticed" || decIdxBusy > reqIdxBusy || len(effsBusy) != 1 {
		t.Fatalf("busy fallback = em=%+v effects=%+v", emBusy, effsBusy)
	}
	if _, _, hasHab := habitatActionIn(emBusy); hasHab {
		t.Fatalf("busy tick emitted a body action: %+v", emBusy)
	}
}
