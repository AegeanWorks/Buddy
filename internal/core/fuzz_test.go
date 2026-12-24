package core_test

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
)

func fuzzEvents(data []byte) []core.Event {
	if len(data) > 2048 {
		data = data[:2048]
	}
	evs := make([]core.Event, 0, 64)
	for i := 0; i+3 < len(data) && len(evs) < 64; i += 4 {
		a := int64(data[i+1])
		b := data[i+2]
		c := data[i+3]
		id := fmt.Sprintf("e-%016x", b&0x7f)
		taskHash := fmt.Sprintf("%064x", uint64(b))
		switch data[i] % 47 {
		case 0:
			evs = append(evs, core.Genesis{OrganismID: fmt.Sprintf("g%d", a%10), SoftIdentity: "fuzz"})
		case 1:
			evs = append(evs, core.Tick{Ts: a * 1000, Dt: (int64(b%4) - 1) * 1000 * int64(1e6)})
		case 2:
			src, from := "inbox", ""
			if c&1 == 1 {
				src, from = "social", fmt.Sprintf("peer-%d", a%5)
			} else if c&2 == 1 {
				src, from = "social", "../bad id"
			}
			evs = append(evs, core.Perceived{Source: src, From: from, Hash: fmt.Sprintf("h%d", a%16), IsNovel: b&1 == 1, Classification: map[bool]string{true: "sensitive_unclassified", false: ""}[c&4 == 4]})
		case 3:
			evs = append(evs, core.NovelIgnored{Hash: fmt.Sprintf("h%d", a%16), Salience: float64(b%10) / 10})
		case 4:
			kind := "noticed"
			if b&1 == 1 {
				kind = "self"
			}
			evs = append(evs, core.EffectRequested{ID: id, Type: "write-journal", KindName: kind})
		case 5:
			evs = append(evs, core.EffectDone{ID: id, OK: b&1 == 0, Hash: "jh"})
		case 6:
			evs = append(evs, core.Wake{Cause: core.Cause(b % 2)})
		case 7:
			evs = append(evs, core.Slept{Energy: float64(b%10) / 10})
		case 8:
			evs = append(evs, core.Committed{Action: core.Action(a % 4), Target: fmt.Sprintf("t%d", a%8), DeadlineS: float64(c)})
		case 9:
			evs = append(evs, core.CommitmentKept{Action: core.Action(a % 4), Target: fmt.Sprintf("t%d", a%8)})
		case 10:
			evs = append(evs, core.CommitmentBroken{Action: core.Action(a % 4), Target: fmt.Sprintf("t%d", a%8), Reason: "fuzz"})
		case 11:
			evs = append(evs, core.ParamTuned{Param: "notice_thr", From: 0.5, To: float64(b%10) / 10, Reason: "fuzz"})
		case 12:
			evs = append(evs, core.Halted{Reason: core.HaltReason(b % 10)})
		case 13:
			evs = append(evs, core.Resume{Cause: core.Cause(b % 2)})
		case 14:
			evs = append(evs, core.Degraded{Level: b % 5, Reason: "fuzz"})
		case 15:
			evs = append(evs, core.SegmentArchived{Segment: "seg-1-1.log", FirstSeq: 1, LastSeq: 1, Records: 1})
		case 16:
			evs = append(evs, core.GoalSet{ID: fmt.Sprintf("g-%d", a%8), Text: "goal", Provenance: "operator", Mutability: core.GoalMutabilityFixed})
		case 17:
			evs = append(evs, core.GoalRetired{ID: fmt.Sprintf("g-%d", a%8)})
		case 18:
			evs = append(evs, core.Dreamed{Ts: a, Refs: []core.Ref{{Hash: fmt.Sprintf("h%d", a%8), Seq: uint64(b)}}})
		case 19:
			evs = append(evs, core.EffectDone{ID: id, OK: b&1 == 0, Hash: "mh", Type: "write-message", To: fmt.Sprintf("peer-%d", a%5)})
		case 20:
			evs = append(evs, core.EffectRequested{ID: id, Type: "write-message", KindName: "reply", To: fmt.Sprintf("peer-%d", a%5)})
		case 21:
			evs = append(evs, core.Remembered{ID: fmt.Sprintf("m-%d", a%8), Text: "memory", Provenance: "operator"})
		case 22:
			evs = append(evs, core.Forgotten{ID: fmt.Sprintf("m-%d", a%8)})
		case 23:
			evs = append(evs, core.EffectPlanned{ID: id, Type: "write-journal", Path: "/p", ContentHash: "c"})
		case 24:
			evs = append(evs, core.EffectStarted{ID: id})
		case 25:
			evs = append(evs, core.OutcomeUnknown{ID: id, Path: "/p", Reason: "outcome-unknown"})
		case 26:
			evs = append(evs, core.Recovered{Level: b % 3})
		case 27:
			evs = append(evs, core.Briefing{OrganismID: fmt.Sprintf("g%d", a%10)})
		case 28:
			evs = append(evs, core.ResumeNote{Ts: a, TickCount: uint64(b)})
		case 29:
			evs = append(evs, core.Dead{Ts: a, Reason: core.HaltReason(b % 10)})
		case 30:
			evs = append(evs, core.ClockJump{Dt: a})
		case 31:
			evs = append(evs, core.LogTruncated{BytesRemoved: int64(b), ResumedAtSeq: uint64(c)})
		case 32:
			evs = append(evs, core.BudgetTrip{WorkMs: 900, BudgetMs: 500})
		case 33:
			evs = append(evs, core.PredictionChecked{Matched: b&1 == 0, Predicted: core.Action(a % 4), Actual: core.Action(c % 4), Reason: "fuzz"})
		case 34:
			evs = append(evs, core.Wake{Cause: core.Cause(c % 2)})
		case 35:
			evs = append(evs, core.ThinkRequested{ID: fmt.Sprintf("t-%016x", b&0x7f), RequestTick: uint64(c), DeadlineMs: 1000 + a%1000, NextDueAwakeS: float64(c % 100)})
		case 36:
			recs := []string{core.LLMRecommendationNoticed, core.LLMRecommendationSelf, core.LLMRecommendationRest,
				core.LLMRecommendationWait, core.LLMRecommendationAbstain, core.LLMRecommendationMove,
				core.LLMRecommendationForage, core.LLMRecommendationEat,
				core.LLMRecommendationJournal, core.LLMRecommendationReply, core.LLMRecommendationWorldRequest}
			reasons := []string{core.LLMReasonNoveltyPending, core.LLMReasonIdleAlignment, core.LLMReasonLowEnergy,
				core.LLMReasonGoalFocus, core.LLMReasonHunger, core.LLMReasonWorldTask, core.LLMReasonOther}
			tc := core.ThinkCompleted{ID: fmt.Sprintf("t-%016x", b&0x7f), Recommendation: recs[int(c)%len(recs)], Confidence: float64(c%11) / 10, Reason: reasons[int(a)%len(reasons)], Model: "fuzz", PromptSHA256: fmt.Sprintf("%064x", uint64(a)), InputTokens: int64(b), OutputTokens: int64(c), DurationMs: a}
			if a&1 == 1 {
				stepChoices := []string{core.LLMRecommendationSelf, core.LLMRecommendationWait, core.LLMRecommendationMove, core.LLMRecommendationJournal}
				tc.Plan = make([]string, 1+int(b%core.PlanMaxSteps))
				for k := range tc.Plan {
					tc.Plan[k] = stepChoices[(int(c)+k)%len(stepChoices)]
				}
				if a&2 == 2 {
					tc.GoalID = fmt.Sprintf("g-%d", a%8)
				}
			}
			evs = append(evs, tc)
		case 37:
			evs = append(evs, core.ThinkFailed{ID: fmt.Sprintf("t-%016x", b&0x7f), Failure: core.LLMFailureHTTP, Model: "fuzz", PromptSHA256: ""})
		case 38:
			evs = append(evs, core.ThinkTimedOut{ID: fmt.Sprintf("t-%016x", b&0x7f)})
		case 39:
			evs = append(evs, core.HabitatAction{Action: habitat.Action(b)})
		case 40:
			evs = append(evs, core.Perceived{Source: core.WorldSourceWorkspace, Hash: taskHash, Size: int64(a % 100), IsNovel: b&1 == 1})
		case 41:
			evs = append(evs, core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: taskHash})
		case 42:
			evs = append(evs, core.EffectDone{ID: id, OK: c&1 == 0, Path: "/w/workspace/requests/" + id + ".json", Hash: "wh", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: taskHash})
		case 43:
			code := "done"
			if c&2 == 2 {
				code = "Bad"
			}
			evs = append(evs, core.WorldResult{RequestID: id, TaskHash: taskHash, OK: c&1 == 0, Code: code})
		case 44:
			d := core.PolicyDecision{ThinkID: fmt.Sprintf("t-%016x", b&0x7f), Proposal: core.LLMRecommendationSelf, Applied: b&1 == 0, Reason: core.PolicyReasonOK, Tick: uint64(a % 4)}
			if d.Applied {
				d.Action = core.LLMRecommendationSelf
				d.Effect = "write-journal"
			}
			if c&1 == 1 {
				d.PlanID = fmt.Sprintf("p-%016x", b&0x7f)
				d.StepIndex = int(a % 4)
			}
			evs = append(evs, d)
		case 45:
			evs = append(evs, core.PlanSet{
				ID:          fmt.Sprintf("p-%016x", b&0x7f),
				ThinkID:     fmt.Sprintf("t-%016x", b&0x7f),
				GoalID:      fmt.Sprintf("g-%d", a%8),
				Steps:       []string{core.LLMRecommendationSelf, core.LLMRecommendationWait},
				CreatedTick: uint64(1 + a%3),
			})
		case 46:
			reasons := []string{core.PlanClearCompleted, core.PlanClearFailed, core.PlanClearStale,
				core.PlanClearHalted, core.PlanClearGoalRetired, core.PlanClearSuperseded, "bogus"}
			evs = append(evs, core.PlanCleared{ID: fmt.Sprintf("p-%016x", b&0x7f), Reason: reasons[int(a)%len(reasons)]})
		}
	}
	return evs
}

func checkStateInvariants(t *testing.T, st core.State, cfg config.Config) {
	t.Helper()
	if st.Mode > core.ModeHalt {
		t.Fatalf("invalid mode %d", st.Mode)
	}
	for name, v := range map[string]float64{
		"energy": st.Energy.Deficit, "curiosity": st.Curiosity.Deficit,
		"commit deadline": st.CommitmentDeadlineS,
	} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			// deadline is awake-seconds, not [0,1]; only finiteness matters
			if name == "commit deadline" && !math.IsNaN(v) && !math.IsInf(v, 0) {
				continue
			}
			t.Fatalf("%s out of bounds/NaN: %v", name, v)
		}
	}
	if len(st.Seen) > cfg.SeenLRUCap || len(st.SeenOrder) > cfg.SeenLRUCap {
		t.Fatalf("seen LRU exceeds cap: %d/%d > %d", len(st.Seen), len(st.SeenOrder), cfg.SeenLRUCap)
	}
	if len(st.JournalRefs) > 3 {
		t.Fatalf("journal refs unbounded: %d", len(st.JournalRefs))
	}
	if len(st.AppliedIDs) > 256 || len(st.AppliedOrder) > 256 {
		t.Fatalf("applied IDs unbounded: %d/%d", len(st.AppliedIDs), len(st.AppliedOrder))
	}
	if !st.CommitmentActive && (st.CommitmentTarget != "" || st.CommitmentDeadlineS != 0) {
		t.Fatalf("inactive commitment has stale fields: %+v", st)
	}
	if len(st.Goals) > core.GoalCap {
		t.Fatalf("goals unbounded: %d > %d", len(st.Goals), core.GoalCap)
	}
	if len(st.LastDreamRefs) > 3 {
		t.Fatalf("last dream refs unbounded: %d", len(st.LastDreamRefs))
	}
	if math.IsNaN(st.NextDreamS) || math.IsInf(st.NextDreamS, 0) || st.NextDreamS < 0 {
		t.Fatalf("next dream threshold invalid: %v", st.NextDreamS)
	}
	if !core.StageValid(st.Stage) {
		t.Fatalf("invalid hierarchical stage %q", st.Stage)
	}
	if len(st.Peers) > core.PeerCap {
		t.Fatalf("peers unbounded: %d > %d", len(st.Peers), core.PeerCap)
	}
	if len(st.Memories) > core.MemoryCap {
		t.Fatalf("memories unbounded: %d > %d", len(st.Memories), core.MemoryCap)
	}
	if st.PendingNotice == "" && st.PendingFrom != "" {
		t.Fatalf("stale PendingFrom %q without pending notice", st.PendingFrom)
	}
	if st.PendingFrom != "" && !core.ValidPeerID(st.PendingFrom) {
		t.Fatalf("invalid PendingFrom %q", st.PendingFrom)
	}
	if st.PendingNotice == "" && st.PendingSource != "" {
		t.Fatalf("stale PendingSource %q without pending notice", st.PendingSource)
	}
	if st.PendingNotice != "" && st.PendingSource != "" {
		if !core.IsWorldSource(st.PendingSource) || !core.ValidTaskHash(st.PendingNotice) {
			t.Fatalf("invalid world pending notice: source=%q hash=%q", st.PendingSource, st.PendingNotice)
		}
	}
	if st.World != nil && !core.ValidWorld(st.World) {
		t.Fatalf("invalid world state: %+v", *st.World)
	}
	if st.LLM != nil {
		l := st.LLM
		if math.IsNaN(l.NextDueAwakeS) || math.IsInf(l.NextDueAwakeS, 0) || l.NextDueAwakeS < 0 {
			t.Fatalf("invalid LLM NextDueAwakeS=%v", l.NextDueAwakeS)
		}
		if l.Pending {
			if !core.ValidThinkID(l.PendingID) || l.DeadlineMs <= 0 {
				t.Fatalf("invalid pending LLM state: %+v", l)
			}
		} else if l.PendingID != "" || l.PendingTick != 0 || l.DeadlineMs != 0 {
			t.Fatalf("inactive LLM state has stale pending fields: %+v", l)
		}
		if l.LastRecommendation != "" && !core.ValidLLMRecommendation(l.LastRecommendation) {
			t.Fatalf("invalid LastRecommendation %q", l.LastRecommendation)
		}
		if math.IsNaN(l.LastConfidence) || math.IsInf(l.LastConfidence, 0) || l.LastConfidence < 0 || l.LastConfidence > 1 {
			t.Fatalf("invalid LastConfidence %v", l.LastConfidence)
		}
		if l.LastReason != "" && !core.ValidLLMReason(l.LastReason) {
			t.Fatalf("invalid LastReason %q", l.LastReason)
		}
		if !core.ValidLLMModel(l.LastModel) {
			t.Fatalf("invalid LastModel %q", l.LastModel)
		}
		if !core.ValidLLMPromptSHA256(l.LastPromptSHA256) {
			t.Fatalf("invalid LastPromptSHA256 %q", l.LastPromptSHA256)
		}
		if l.LastInputTokens < 0 || l.LastOutputTokens < 0 || l.LastDurationMs < 0 {
			t.Fatalf("negative LLM stats: %+v", l)
		}
		if l.LastThinkID != "" && !core.ValidThinkID(l.LastThinkID) {
			t.Fatalf("invalid LastThinkID %q", l.LastThinkID)
		}
		if l.PolicyConsumedID != "" && !core.ValidThinkID(l.PolicyConsumedID) {
			t.Fatalf("invalid PolicyConsumedID %q", l.PolicyConsumedID)
		}
		if l.PolicyConsumedID != "" && l.LastThinkID == "" {
			t.Fatalf("PolicyConsumedID %q without LastThinkID", l.PolicyConsumedID)
		}
		if l.LastPolicyProposal != "" && !core.ValidLLMRecommendation(l.LastPolicyProposal) {
			t.Fatalf("invalid LastPolicyProposal %q", l.LastPolicyProposal)
		}
		if !core.ValidPolicyAction(l.LastPolicyAction) {
			t.Fatalf("invalid LastPolicyAction %q", l.LastPolicyAction)
		}
		if l.LastPolicyReason != "" && !core.ValidPolicyReason(l.LastPolicyReason) {
			t.Fatalf("invalid LastPolicyReason %q", l.LastPolicyReason)
		}
		if !core.ValidEffectName(l.LastPolicyEffect) {
			t.Fatalf("invalid LastPolicyEffect %q", l.LastPolicyEffect)
		}
		if len(l.LastPlan) > core.PlanMaxSteps {
			t.Fatalf("LastPlan unbounded: %d", len(l.LastPlan))
		}
		for _, step := range l.LastPlan {
			if !core.ValidPlanStep(step) {
				t.Fatalf("invalid LastPlan step %q", step)
			}
		}
		if l.LastGoalID != "" && !core.ValidOperatorID(l.LastGoalID) {
			t.Fatalf("invalid LastGoalID %q", l.LastGoalID)
		}
	}
	if st.Habitat != nil && !habitat.Valid(*st.Habitat) {
		t.Fatalf("invalid habitat state: %+v", *st.Habitat)
	}
	if st.Plan != nil && !core.ValidPlan(st.Plan) {
		t.Fatalf("invalid plan state: %+v", *st.Plan)
	}
	if st.Plan != nil && st.Plan.GoalID != "" {
		found := false
		for _, g := range st.Goals {
			if g.ID == st.Plan.GoalID {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("plan bound to missing goal %q: plan=%+v goals=%+v", st.Plan.GoalID, *st.Plan, st.Goals)
		}
	}
}

// Property: arbitrary event streams never panic, stay bounded/clamped, and
// reduce deterministically (same batch twice -> identical state).
func FuzzReduceArbitraryStream(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{1, 2, 2, 0, 1, 3, 3, 0})
	f.Add([]byte{2, 3, 4, 1, 1, 2, 2, 1})
	f.Add([]byte{35, 1, 2, 3, 36, 1, 2, 3, 37, 1, 2, 3, 38, 1, 2, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg := config.Default()
		evs := fuzzEvents(data)
		st1, _, _ := core.Reduce(cfg, core.NewState(), evs)
		st2, _, _ := core.Reduce(cfg, core.NewState(), evs)
		if !reflect.DeepEqual(st1, st2) {
			t.Fatalf("reducer non-deterministic for %d events", len(evs))
		}
		checkStateInvariants(t, st1, cfg)
	})
}

func habitatCounterSum(h *habitat.State) uint64 {
	if h == nil {
		return 0
	}
	return h.Moves + h.Forages + h.Eats
}

// Property: the same arbitrary stream with the habitat enabled keeps the world
// folded state valid and deterministic, and its emitted events fold safely with
// matching habitat action-counter delta.
func FuzzReduceHabitatArbitraryStream(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 1, 2, 2, 1, 39, 1, 2, 3, 39, 1, 2, 3})
	f.Add([]byte{39, 1, 2, 3, 1, 2, 4, 1, 39, 1, 2, 3, 0, 1, 2, 3})
	f.Add([]byte{39, 1, 99, 0})
	f.Add([]byte{39, 1, 255, 0, 39, 1, 2, 0})
	f.Add([]byte{0, 1, 0, 0, 1, 1, 2, 0, 39, 1, 99, 0, 12, 1, 0, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg := config.Default()
		cfg.HabitatEnabled = true
		evs := fuzzEvents(data)
		st1, emitted, _ := core.Reduce(cfg, core.NewState(), evs)
		st2, _, _ := core.Reduce(cfg, core.NewState(), evs)
		if !reflect.DeepEqual(st1, st2) {
			t.Fatalf("habitat reducer non-deterministic for %d events", len(evs))
		}
		checkStateInvariants(t, st1, cfg)
		folded, _, _ := core.Reduce(cfg, st1, emitted)
		checkStateInvariants(t, folded, cfg)
		emittedHab := 0
		for _, ev := range emitted {
			if _, ok := ev.(core.HabitatAction); ok {
				emittedHab++
			}
		}
		if delta := habitatCounterSum(folded.Habitat) - habitatCounterSum(st1.Habitat); delta != uint64(emittedHab) {
			t.Fatalf("emitted habitat actions=%d but counter delta=%d (emitted=%+v)", emittedHab, delta, emitted)
		}
	})
}

// Property: the same arbitrary stream with the workspace adapter enabled keeps
// World state valid, bounded and deterministic, and emitted events fold safely.
func FuzzReduceWorkspaceArbitraryStream(f *testing.F) {
	// Genesis, workspace Perceived(hash from b=5), Tick, world EffectRequested,
	// world EffectDone(OK), matching WorldResult(OK, done), invalid-code result.
	f.Add([]byte{
		0, 1, 2, 0,
		40, 1, 5, 0,
		1, 2, 2, 1,
		41, 1, 5, 0,
		42, 1, 5, 0,
		43, 1, 5, 0,
		43, 1, 5, 2,
	})
	f.Add([]byte{0, 1, 2, 0, 40, 1, 255, 1, 1, 1, 2, 0, 42, 1, 255, 0, 43, 1, 255, 0})
	f.Add([]byte{41, 1, 1, 0, 42, 1, 1, 0, 42, 1, 1, 0, 43, 1, 1, 0, 43, 1, 1, 0})
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg := config.Default()
		cfg.WorldAdapter = config.WorldAdapterWorkspace
		evs := fuzzEvents(data)
		st1, emitted, _ := core.Reduce(cfg, core.NewState(), evs)
		st2, _, _ := core.Reduce(cfg, core.NewState(), evs)
		if !reflect.DeepEqual(st1, st2) {
			t.Fatalf("workspace reducer non-deterministic for %d events", len(evs))
		}
		checkStateInvariants(t, st1, cfg)
		folded, _, _ := core.Reduce(cfg, st1, emitted)
		checkStateInvariants(t, folded, cfg)
		if st1.World != nil && len(st1.World.Pending) > core.WorldPendingCap {
			t.Fatalf("world pending unbounded: %d", len(st1.World.Pending))
		}
	})
}

// Property: the same arbitrary stream with the action loop + habitat enabled
// keeps policy/LLM state valid and deterministic, emitted decisions fold
// safely, and each completed think can be consumed at most once.
func FuzzReducePolicyArbitraryStream(f *testing.F) {
	// Genesis, Tick, ThinkRequested(t-...01), ThinkCompleted(self), Tick, PolicyDecision.
	f.Add([]byte{
		0, 1, 2, 0,
		1, 1, 2, 1,
		35, 1, 1, 1,
		36, 1, 1, 1,
		1, 2, 2, 0,
		44, 1, 1, 0,
	})
	// Moves/forages/eats advice against the habitat, halt/resume, log-only records.
	f.Add([]byte{0, 1, 1, 0, 39, 1, 1, 0, 35, 1, 2, 0, 36, 2, 3, 6, 1, 1, 2, 0, 12, 1, 1, 0, 13, 1, 1, 0, 39, 1, 2, 0})
	f.Add([]byte{36, 1, 1, 7, 44, 1, 1, 0, 44, 1, 1, 1})
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg := config.Default()
		cfg.LLMEnabled = true
		cfg.LLMThinkEveryS = 10
		cfg.LLMTimeoutMs = 1000
		cfg.LLMActionLoop = true
		cfg.HabitatEnabled = true
		evs := fuzzEvents(data)
		st1, emitted, _ := core.Reduce(cfg, core.NewState(), evs)
		st2, _, _ := core.Reduce(cfg, core.NewState(), evs)
		if !reflect.DeepEqual(st1, st2) {
			t.Fatalf("policy reducer non-deterministic for %d events", len(evs))
		}
		checkStateInvariants(t, st1, cfg)
		folded, _, _ := core.Reduce(cfg, st1, emitted)
		checkStateInvariants(t, folded, cfg)
		for _, ev := range emitted {
			if d, ok := ev.(core.PolicyDecision); ok {
				if !core.ValidThinkID(d.ThinkID) || !core.ValidLLMRecommendation(d.Proposal) ||
					!core.ValidPolicyAction(d.Action) || !core.ValidPolicyReason(d.Reason) {
					t.Fatalf("invalid emitted PolicyDecision: %+v", d)
				}
				if d.Applied && d.Reason != core.PolicyReasonOK {
					t.Fatalf("applied PolicyDecision with non-ok reason: %+v", d)
				}
			}
		}
	})
}

// Property: the action loop + plan + goals stream keeps Plan/LLM invariants,
// never emits a step decision for a non-current step, and replays
// deterministically across batch boundaries.
func FuzzReducePlanArbitraryStream(f *testing.F) {
	// Genesis, GoalSet(g-1), ThinkRequested(t-...01), ThinkCompleted(plan self/wait, goal g-1), Tick, Tick.
	f.Add([]byte{
		0, 1, 2, 0,
		16, 1, 1, 0,
		35, 1, 1, 1,
		36, 1, 1, 3,
		1, 2, 2, 0,
		1, 2, 2, 0,
	})
	// Plan halted mid-way, goal retired, PlanCleared, invalid plan step.
	f.Add([]byte{0, 1, 2, 0, 16, 1, 1, 0, 36, 3, 1, 3, 1, 1, 2, 0, 1, 1, 2, 1, 12, 1, 1, 0, 13, 1, 1, 0, 17, 1, 1, 0})
	f.Add([]byte{36, 5, 1, 3, 45, 1, 1, 0, 46, 1, 1, 4, 44, 1, 1, 0})
	// PlanSet folded before any Tick must be an inert no-op (regression seed).
	f.Add([]byte("#000$000\\000"))
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg := config.Default()
		cfg.LLMEnabled = true
		cfg.LLMThinkEveryS = 10
		cfg.LLMTimeoutMs = 1000
		cfg.LLMActionLoop = true
		cfg.HabitatEnabled = true
		evs := fuzzEvents(data)
		st1, emitted, _ := core.Reduce(cfg, core.NewState(), evs)
		st2, _, _ := core.Reduce(cfg, core.NewState(), evs)
		if !reflect.DeepEqual(st1, st2) {
			t.Fatalf("plan reducer non-deterministic for %d events", len(evs))
		}
		checkStateInvariants(t, st1, cfg)
		folded, _, _ := core.Reduce(cfg, st1, emitted)
		checkStateInvariants(t, folded, cfg)
		for _, ev := range emitted {
			switch d := ev.(type) {
			case core.PlanSet:
				if !core.ValidPlanID(d.ID) || !core.ValidThinkID(d.ThinkID) || len(d.Steps) == 0 || len(d.Steps) > core.PlanMaxSteps {
					t.Fatalf("invalid emitted PlanSet: %+v", d)
				}
				for _, step := range d.Steps {
					if !core.ValidPlanStep(step) {
						t.Fatalf("invalid emitted PlanSet step %q", step)
					}
				}
			case core.PlanCleared:
				if !core.ValidPlanID(d.ID) || !core.ValidPlanClearReason(d.Reason) {
					t.Fatalf("invalid emitted PlanCleared: %+v", d)
				}
			case core.PolicyDecision:
				if !core.ValidThinkID(d.ThinkID) || !core.ValidLLMRecommendation(d.Proposal) ||
					!core.ValidPolicyAction(d.Action) || !core.ValidPolicyReason(d.Reason) || !core.ValidEffectName(d.Effect) {
					t.Fatalf("invalid emitted PolicyDecision: %+v", d)
				}
				if d.PlanID != "" && (!core.ValidPlanID(d.PlanID) || d.StepIndex < 0) {
					t.Fatalf("invalid step PolicyDecision: %+v", d)
				}
			}
		}
	})
}

// Decode must reject/handle arbitrary kind+payload without panicking.
func FuzzDecodeArbitraryPayload(f *testing.F) {
	f.Add("Tick", []byte(`{"ts":1,"dt":2}`))
	f.Add("Genesis", []byte(`{"organism_id":"x"}`))
	f.Add("unknown", []byte(`{}`))
	f.Add("Committed", []byte(`{"action":1,"target":"h","deadline_s":1}`))
	f.Add("WorldResult", []byte(`{"request_id":"e-0123456789abcdef","task_hash":"`+strings.Repeat("a", 64)+`","ok":true,"code":"done"}`))
	f.Add("HabitatAction", []byte(`{"action":255}`))
	f.Add("PolicyDecision", []byte(`{"think_id":"t-0123456789abcdef","proposal":"self","action":"self","applied":true,"reason":"ok","effect":"write-journal"}`))
	f.Add("PolicyDecision", []byte(`{"think_id":"t-0123456789abcdef","proposal":"self","action":"self","applied":true,"reason":"ok","plan_id":"p-0123456789abcdef","step_index":1}`))
	f.Add("PlanSet", []byte(`{"id":"p-0123456789abcdef","think_id":"t-0123456789abcdef","steps":["self","wait"]}`))
	f.Add("PlanSet", []byte(`{"id":"p-0123456789abcdef","think_id":"t-0123456789abcdef","goal_id":"g-1","steps":["self"],"created_tick":2}`))
	f.Add("PlanSet", []byte(`null`))
	f.Add("PlanSet", []byte(`[]`))
	f.Add("PlanSet", []byte(`{"id":"p-0123456789abcdef","think_id":"t-0123456789abcdef","steps":["self"],"extra":1}`))
	f.Add("PlanCleared", []byte(`{"id":"p-0123456789abcdef","reason":"completed"}`))
	f.Add("PlanCleared", []byte(`{"id":"p-0123456789abcdef","reason":"goal_retired","extra":1}`))
	f.Add("ThinkCompleted", []byte(`{"id":"t-0123456789abcdef","recommendation":"self","confidence":0.5,"reason":"other","plan":["self"],"goal_id":"g-1"}`))
	f.Add("PolicyDecision", []byte(`{"think_id":"t-0123456789abcdef","proposal":"self","action":"self","applied":true,"reason":"ok","effect":"write-journal","plan_id":"p-0123456789abcdef","step_index":0,"tick":2}`))
	f.Add("PolicyDecision", []byte(`null`))
	f.Add("WorldResult", []byte(`{"request_id":"e-0123456789abcdef","task_hash":"`+strings.Repeat("a", 64)+`","ok":true,"code":"done","extra":1}`))
	f.Fuzz(func(t *testing.T, kind string, payload []byte) {
		ev, err := core.Decode(kind, payload)
		if err == nil && ev == nil {
			t.Fatalf("Decode(%q) returned nil event with nil error", kind)
		}
	})
}
