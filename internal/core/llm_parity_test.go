package core_test

import (
	"reflect"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestLLMAdviceDoesNotChangeBehavior(t *testing.T) {
	offCfg := config.Default()
	onCfg := llmCfg()
	st := core.NewState()
	st.OrganismID = "buddy-parity"
	st.AwakeSeconds = 10

	offSt, offEm, offEff := core.Reduce(offCfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	onSt1, onEm, onEff := core.Reduce(onCfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if len(offEff) != len(onEff) {
		t.Fatalf("effects changed by LLM config: off=%v on=%v", offEff, onEff)
	}
	if !reflect.DeepEqual(onSt1, offSt) {
		t.Fatal("first-pass Tick state changed by LLM config")
	}
	offSt2, _, _ := core.Reduce(offCfg, offSt, offEm)
	onSt, _, _ := core.Reduce(onCfg, onSt1, onEm)
	var req core.ThinkRequested
	for _, ev := range onEm {
		if tr, ok := ev.(core.ThinkRequested); ok {
			req = tr
		}
	}
	if req.ID == "" {
		t.Fatalf("expected ThinkRequested, emitted=%v", onEm)
	}
	onBase := onSt.Clone()
	onBase.LLM = nil
	if !reflect.DeepEqual(onBase, offSt2) {
		t.Fatal("folded ThinkRequested changed non-LLM state")
	}
	if !reflect.DeepEqual(core.PredictNext(onCfg, onSt), core.PredictNext(offCfg, offSt2)) {
		t.Fatal("prediction changed while think pending")
	}

	completedSt, _, _ := core.Reduce(onCfg, onSt, []core.Event{core.ThinkCompleted{
		ID:             req.ID,
		Recommendation: core.LLMRecommendationSelf,
		Confidence:     0.75,
		Reason:         core.LLMReasonIdleAlignment,
		Model:          "local-model",
		PromptSHA256:   strings.Repeat("a", 64),
		InputTokens:    12,
		OutputTokens:   3,
		DurationMs:     42,
	}})
	if completedSt.LLM == nil || completedSt.LLM.Completed != 1 || completedSt.LLM.Pending {
		t.Fatalf("think completion not folded: %+v", completedSt.LLM)
	}
	completedBase := completedSt.Clone()
	completedBase.LLM = nil
	if !reflect.DeepEqual(completedBase, offSt2) {
		t.Fatal("ThinkCompleted changed non-LLM state")
	}
	if !reflect.DeepEqual(core.PredictNext(onCfg, completedSt), core.PredictNext(offCfg, offSt2)) {
		t.Fatal("prediction changed after think advice")
	}
}
