package core_test

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func llmCfg() config.Config {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	return cfg
}

func TestThinkRequestedSchedulingQuietAwakeTick(t *testing.T) {
	cfg := llmCfg()
	st := core.NewState()
	st.OrganismID = "buddy-think"
	st.AwakeSeconds = 10
	// Idle is below the 150s window, so this is a quiet awake tick.
	st1, em, effs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if len(effs) != 0 {
		t.Fatalf("unexpected effects on quiet tick: %v", effs)
	}
	var got core.ThinkRequested
	for _, e := range em {
		if tr, ok := e.(core.ThinkRequested); ok {
			got = tr
			break
		}
	}
	if got.ID == "" {
		t.Fatalf("expected ThinkRequested on due quiet tick; emitted=%v", em)
	}
	if !core.ValidThinkID(got.ID) {
		t.Fatalf("invalid think id %q", got.ID)
	}
	if got.RequestTick != 1 || got.DeadlineMs != 2000 || got.NextDueAwakeS != 20 {
		t.Fatalf("unexpected request: %+v", got)
	}
	st2, _, _ := core.Reduce(cfg, st1, em)
	if st2.LLM == nil || !st2.LLM.Pending || st2.LLM.PendingID != got.ID ||
		st2.LLM.PendingTick != 1 || st2.LLM.DeadlineMs != 2000 || st2.LLM.Requests != 1 {
		t.Fatalf("think state after request = %+v", st2.LLM)
	}
}

func TestThinkRequestedNotScheduledWhenBusyOrDisabled(t *testing.T) {
	cfg := llmCfg()
	checkNoThink := func(name string, st core.State, c config.Config) {
		t.Helper()
		_, em, _ := core.Reduce(c, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
		for _, e := range em {
			if _, ok := e.(core.ThinkRequested); ok {
				t.Fatalf("%s: unexpected ThinkRequested in %v", name, em)
			}
		}
	}
	base := func() core.State {
		s := core.NewState()
		s.OrganismID = "buddy-think"
		s.AwakeSeconds = 10
		return s
	}
	disabled := config.Default()
	checkNoThink("disabled", base(), disabled)

	deg := base()
	deg, _ = reduceWithEvents(t, cfg, deg, []core.Event{core.Degraded{Level: 3, Reason: "budget"}})
	checkNoThink("degraded", deg, cfg)

	asleep := base()
	asleep.Mode = core.ModeAsleep
	asleep.Energy.Deficit = 0.5
	checkNoThink("asleep", asleep, cfg)

	notice := base()
	notice.PendingNotice = "h"
	checkNoThink("pending notice action", notice, cfg)

	active := base()
	active.ActiveEffectID = "e-0123456789abcdef"
	checkNoThink("active async effect", active, cfg)

	pending, _ := pendingStateFromTick(t, cfg)
	checkNoThink("already pending", pending, cfg)
}

func pendingStateFromTick(t *testing.T, cfg config.Config) (core.State, core.ThinkRequested) {
	t.Helper()
	st := core.NewState()
	st.OrganismID = "buddy-think"
	st.AwakeSeconds = cfg.LLMThinkEveryS
	st1, em, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	var req core.ThinkRequested
	for _, e := range em {
		if tr, ok := e.(core.ThinkRequested); ok {
			req = tr
			break
		}
	}
	if req.ID == "" {
		t.Fatalf("no ThinkRequested; emitted=%v", em)
	}
	out, _, _ := core.Reduce(cfg, st1, em)
	return out, req
}

func reduceWithEvents(t *testing.T, cfg config.Config, st core.State, evs []core.Event) (core.State, []core.Event) {
	t.Helper()
	st1, em, _ := core.Reduce(cfg, st, evs)
	if len(em) > 0 {
		st2, _, _ := core.Reduce(cfg, st1, em)
		return st2, em
	}
	return st1, em
}

func TestThinkCompletedAndFailedResolution(t *testing.T) {
	cfg := llmCfg()
	pending, req := pendingStateFromTick(t, cfg)
	promptHash := strings.Repeat("a", 64)
	out, _ := reduceWithEvents(t, cfg, pending, []core.Event{core.ThinkCompleted{
		ID:             req.ID,
		Recommendation: core.LLMRecommendationSelf,
		Confidence:     0.75,
		Reason:         core.LLMReasonIdleAlignment,
		Model:          "local-model",
		PromptSHA256:   promptHash,
		InputTokens:    12,
		OutputTokens:   3,
		DurationMs:     42,
	}})
	llm := out.LLM
	if llm == nil || llm.Pending || llm.Completed != 1 || llm.Requests != 1 {
		t.Fatalf("resolved state = %+v", llm)
	}
	if llm.LastRecommendation != core.LLMRecommendationSelf || llm.LastConfidence != 0.75 ||
		llm.LastReason != core.LLMReasonIdleAlignment || llm.LastModel != "local-model" ||
		llm.LastPromptSHA256 != promptHash || llm.LastInputTokens != 12 ||
		llm.LastOutputTokens != 3 || llm.LastDurationMs != 42 ||
		llm.LastRequestTick != req.RequestTick || llm.LastResultTick != out.TickCount {
		t.Fatalf("last think fields = %+v", llm)
	}

	// A non-matching completion is ignored and does not overwrite the last result.
	lateOut, _ := reduceWithEvents(t, cfg, out, []core.Event{core.ThinkCompleted{
		ID:             "t-0000000000000000",
		Recommendation: core.LLMRecommendationWait,
		Confidence:     0.5,
		Reason:         core.LLMReasonOther,
		Model:          "other",
		PromptSHA256:   promptHash,
	}})
	if lateOut.LLM.Ignored != 1 || lateOut.LLM.LastRecommendation != core.LLMRecommendationSelf {
		t.Fatalf("late completion handling = %+v", lateOut.LLM)
	}

	pending2, req2 := pendingStateFromTick(t, cfg)
	failedOut, _ := reduceWithEvents(t, cfg, pending2, []core.Event{core.ThinkFailed{
		ID:           req2.ID,
		Failure:      core.LLMFailureHTTP,
		Model:        "local-model",
		DurationMs:   9,
		PromptSHA256: "",
	}})
	if failedOut.LLM == nil || failedOut.LLM.Pending || failedOut.LLM.Failed != 1 ||
		failedOut.LLM.LastRecommendation != "" {
		t.Fatalf("failed state = %+v", failedOut.LLM)
	}
}

func TestThinkTimeoutOnTickAndNoSameTickRetry(t *testing.T) {
	cfg := llmCfg()
	pending, req := pendingStateFromTick(t, cfg)
	// New reservation: schedule the next due at 10 + 10 = 20 awake seconds; at
	// tick Ts=2001 > deadline 2000, the timeout wins and no new request is armed.
	pending.AwakeSeconds = 100
	st1, em, _ := core.Reduce(cfg, pending, []core.Event{core.Tick{Ts: 2001, Dt: 0}})
	sawTimeout := false
	for _, e := range em {
		if to, ok := e.(core.ThinkTimedOut); ok {
			if to.ID != req.ID {
				t.Fatalf("timeout id = %q, want %q", to.ID, req.ID)
			}
			sawTimeout = true
		}
		if _, ok := e.(core.ThinkRequested); ok {
			t.Fatalf("same-tick retry after timeout: %v", em)
		}
	}
	if !sawTimeout {
		t.Fatalf("expected ThinkTimedOut, got %v", em)
	}
	out, _, _ := core.Reduce(cfg, st1, em)
	if out.LLM == nil || out.LLM.Pending || out.LLM.Timeouts != 1 || out.LLM.Requests != 1 {
		t.Fatalf("timeout state = %+v", out.LLM)
	}
}

func TestThinkHaltClearsPendingWithCOW(t *testing.T) {
	cfg := llmCfg()
	pending, _ := pendingStateFromTick(t, cfg)
	orig := pending.Clone()
	out, _ := reduceWithEvents(t, cfg, pending, []core.Event{core.Halted{Reason: core.HaltVeto}})
	if out.LLM == nil || out.LLM.Pending || out.LLM.PendingID != "" || out.LLM.DeadlineMs != 0 {
		t.Fatalf("halt did not clear pending think: %+v", out.LLM)
	}
	if pending.LLM.Pending != true || pending.LLM.PendingID == "" {
		t.Fatal("halting a batch mutated the caller's LLM state (COW violation)")
	}
	if !reflect.DeepEqual(orig, pending) {
		t.Fatal("pending state changed before halt")
	}
}

func TestThinkStateCloneDeepCopiesPointer(t *testing.T) {
	st := core.NewState()
	st.LLM = &core.LLMState{Pending: true, PendingID: "t-0123456789abcdef", Requests: 1}
	c := st.Clone()
	if c.LLM == nil || c.LLM == st.LLM || !reflect.DeepEqual(*c.LLM, *st.LLM) {
		t.Fatalf("clone did not deep-copy LLM pointer: st=%p clone=%p", st.LLM, c.LLM)
	}
	c.LLM.Requests = 2
	if st.LLM.Requests != 1 {
		t.Fatal("mutating cloned LLM state changed original")
	}
}

func TestThinkInvalidFieldsAreInertNoOps(t *testing.T) {
	cfg := llmCfg()
	pending, req := pendingStateFromTick(t, cfg)
	bad := []core.Event{
		core.ThinkRequested{ID: "bad", DeadlineMs: 10, NextDueAwakeS: 1},
		core.ThinkRequested{ID: "t-0123456789abcdef", DeadlineMs: 0, NextDueAwakeS: 1},
		core.ThinkRequested{ID: "t-0123456789abcdef", DeadlineMs: 10, NextDueAwakeS: math.NaN()},
		core.ThinkCompleted{ID: req.ID, Recommendation: "bogus", Confidence: 0.5, Reason: core.LLMReasonOther, PromptSHA256: strings.Repeat("a", 64)},
		core.ThinkCompleted{ID: req.ID, Recommendation: core.LLMRecommendationSelf, Confidence: math.NaN(), Reason: core.LLMReasonOther, PromptSHA256: strings.Repeat("a", 64)},
		core.ThinkCompleted{ID: req.ID, Recommendation: core.LLMRecommendationSelf, Confidence: 0.5, Reason: core.LLMReasonOther, PromptSHA256: "short"},
		core.ThinkCompleted{ID: req.ID, Recommendation: core.LLMRecommendationSelf, Confidence: 0.5, Reason: core.LLMReasonOther, PromptSHA256: strings.Repeat("a", 64), InputTokens: -1},
		core.ThinkFailed{ID: req.ID, Failure: "bogus"},
		core.ThinkFailed{ID: req.ID, Failure: core.LLMFailureHTTP, PromptSHA256: "bad"},
		core.ThinkTimedOut{ID: "bad"},
	}
	for i, ev := range bad {
		out := reduceAll(cfg, pending, []core.Event{ev})
		if !reflect.DeepEqual(pending, out) {
			t.Fatalf("invalid event %d changed state:\n in=%+v\nout=%+v", i, pending.LLM, out.LLM)
		}
	}
}

func TestLLMStateNilOmittedFromLegacyJSON(t *testing.T) {
	legacy, err := json.Marshal(core.NewState())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(legacy), `"llm"`) {
		t.Fatalf("nil LLM state leaked into legacy JSON: %s", legacy)
	}
	st := core.NewState()
	st.LLM = &core.LLMState{Requests: 1}
	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"llm"`) {
		t.Fatalf("non-nil LLM state missing from JSON: %s", b)
	}
}
