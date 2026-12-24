package run

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/store"
	"buddy/internal/shell/think"
)

func TestThinkActionLoopAppliesAdviceAndReplays(t *testing.T) {
	cfg := thinkRunCfg()
	cfg.LLMActionLoop = true
	h := newThinkHarness(t, cfg)
	prompts := make(chan []byte, 4)
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		select {
		case prompts <- append([]byte(nil), prompt...):
		default:
		}
		return think.Result{
			OK:             true,
			Recommendation: core.LLMRecommendationSelf,
			Confidence:     0.8,
			Reason:         core.LLMReasonIdleAlignment,
			Model:          "fake-model",
			PromptSHA256:   think.PromptDigestFor(think.SystemPromptActionLoop, prompt),
			InputTokens:    11,
			OutputTokens:   4,
			DurationMs:     7,
		}
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatalf("think request tick: %v", err)
	}
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Completed == 1 && st.LLM.PolicyApplied == 1
	})
	var prompt []byte
	select {
	case prompt = <-prompts:
	default:
		t.Fatal("fake thinker was not called")
	}
	if !strings.Contains(string(prompt), `"schema_version":3`) || !strings.Contains(string(prompt), `"allowed_actions"`) {
		t.Fatalf("runner did not send the action-loop prompt: %s", prompt)
	}
	st := h.sess.St
	if st.LLM == nil || st.LLM.LastPolicyProposal != core.LLMRecommendationSelf ||
		st.LLM.LastPolicyAction != core.LLMRecommendationSelf || st.LLM.LastPolicyReason != core.PolicyReasonOK ||
		st.LLM.PolicyConsumedID != st.LLM.LastThinkID {
		t.Fatalf("policy state = %+v", st.LLM)
	}
	if st.LastAction != core.ActionSelf || st.JournalCount != 1 {
		t.Fatalf("policy self not applied: action=%v journals=%d", st.LastAction, st.JournalCount)
	}
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	decIdx, reqIdx := -1, -1
	for i, rec := range recs {
		if d, ok := rec.Event.(core.PolicyDecision); ok && d.Applied && d.Action == core.LLMRecommendationSelf {
			decIdx = i
		}
		if e, ok := rec.Event.(core.EffectRequested); ok && e.KindName == "self" && reqIdx < 0 {
			reqIdx = i
		}
	}
	if decIdx < 0 || reqIdx < 0 || decIdx > reqIdx {
		t.Fatalf("log ordering: PolicyDecision idx=%d self request idx=%d", decIdx, reqIdx)
	}
	h.replayEqualsLive(t)
}

func TestThinkActionLoopRestChoosesSleep(t *testing.T) {
	cfg := thinkRunCfg()
	cfg.LLMActionLoop = true
	h := newThinkHarness(t, cfg)
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		return think.Result{
			OK:             true,
			Recommendation: core.LLMRecommendationRest,
			Confidence:     0.8,
			Reason:         core.LLMReasonLowEnergy,
			Model:          "fake-model",
			PromptSHA256:   think.PromptDigestFor(think.SystemPromptActionLoop, prompt),
			InputTokens:    11,
			OutputTokens:   4,
			DurationMs:     7,
		}
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatalf("think request tick: %v", err)
	}
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Completed == 1 && st.LLM.PolicyApplied == 1
	})
	st := h.sess.St
	if st.Mode != core.ModeAsleep || st.LastAction != core.ActionSleep || st.LLM.LastPolicyAction != core.LLMRecommendationRest {
		t.Fatalf("policy rest state = mode=%v action=%v policy=%+v", st.Mode, st.LastAction, st.LLM)
	}
	h.replayEqualsLive(t)
}

func TestThinkPlanAdoptionStepsAndReplay(t *testing.T) {
	cfg := thinkRunCfg()
	cfg.LLMActionLoop = true
	h := newThinkHarness(t, cfg)
	var sawPlanPrompt atomic.Bool
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		if strings.Contains(string(prompt), `"schema_version":3`) && strings.Contains(string(prompt), `"allowed_actions"`) {
			sawPlanPrompt.Store(true)
		}
		return think.Result{
			OK:             true,
			Recommendation: core.LLMRecommendationSelf,
			Confidence:     0.8,
			Reason:         core.LLMReasonGoalFocus,
			Model:          "fake-model",
			PromptSHA256:   think.PromptDigestFor(think.SystemPromptActionLoop, prompt),
			InputTokens:    11,
			OutputTokens:   5,
			DurationMs:     7,
			Plan:           []string{core.LLMRecommendationSelf, core.PolicyActionWait},
		}
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatalf("think request tick: %v", err)
	}
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Completed == 1
	})
	if !sawPlanPrompt.Load() {
		t.Fatal("runner did not send the schema-3 plan prompt")
	}
	// The tick that drained ThinkCompleted also adopted the plan (no journal yet).
	if h.sess.St.Plan == nil || h.sess.St.Plan.Next != 0 || len(h.sess.St.Plan.Steps) != 2 || !core.ValidPlan(h.sess.St.Plan) {
		t.Fatalf("plan after adoption tick = %+v", h.sess.St.Plan)
	}
	if h.sess.St.LLM.PolicyApplied != 1 || h.sess.St.LLM.LastPolicyAction != core.PolicyActionPlan {
		t.Fatalf("adoption policy state = %+v", h.sess.St.LLM)
	}
	// Next tick executes step 0 (self journal).
	if err := h.tickAfter(500 * time.Millisecond); err != nil {
		t.Fatalf("step 0 tick: %v", err)
	}
	if h.sess.St.JournalCount != 1 || h.sess.St.LLM.PolicyApplied != 2 || h.sess.St.Plan == nil || h.sess.St.Plan.Next != 1 {
		t.Fatalf("after step 0: journals=%d llm=%+v plan=%+v", h.sess.St.JournalCount, h.sess.St.LLM, h.sess.St.Plan)
	}
	if h.sess.St.LLM.LastPolicyAction != core.LLMRecommendationSelf || h.sess.St.LLM.LastPolicyEffect != "write-journal" {
		t.Fatalf("step 0 last policy = %+v", h.sess.St.LLM)
	}
	// Next tick executes step 1 (wait) and completes the plan.
	if err := h.tickAfter(500 * time.Millisecond); err != nil {
		t.Fatalf("step 1 tick: %v", err)
	}
	if h.sess.St.Plan != nil || h.sess.St.LLM.PolicyApplied != 3 || h.sess.St.LLM.LastPolicyAction != core.PolicyActionWait {
		t.Fatalf("after step 1: plan=%+v llm=%+v", h.sess.St.Plan, h.sess.St.LLM)
	}
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	sawPlanSet, sawStep0, sawStep1 := false, false, false
	for _, rec := range recs {
		switch ev := rec.Event.(type) {
		case core.PlanSet:
			sawPlanSet = true
		case core.PolicyDecision:
			if ev.PlanID != "" && ev.StepIndex == 0 && ev.Applied {
				sawStep0 = true
			}
			if ev.PlanID != "" && ev.StepIndex == 1 && ev.Applied && ev.Action == core.PolicyActionWait {
				sawStep1 = true
			}
		}
	}
	if !sawPlanSet || !sawStep0 || !sawStep1 {
		t.Fatalf("plan log records missing: set=%v step0=%v step1=%v", sawPlanSet, sawStep0, sawStep1)
	}
	h.replayEqualsLive(t)
}
