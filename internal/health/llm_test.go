package health_test

import (
	"reflect"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/health"
	"buddy/internal/shell/store"
)

func TestHealthIgnoresLLMState(t *testing.T) {
	offCfg := config.Default()
	onCfg := offCfg
	onCfg.LLMEnabled = true
	onCfg.LLMThinkEveryS = 10
	onCfg.LLMTimeoutMs = 1000
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectDone{ID: "e", OK: true}),
		rec(3, core.Tick{Ts: 2000}),
		rec(4, core.ThinkRequested{ID: "t-0123456789abcdef", RequestTick: 1, DeadlineMs: 3000, NextDueAwakeS: 10}),
	}
	baseSt := core.NewState()
	base := health.Assess(offCfg, recs[:3], baseSt, 12_000)

	llmSt := core.NewState()
	llmSt.LLM = &core.LLMState{
		Pending: true, PendingID: "t-0123456789abcdef", PendingTick: 1, DeadlineMs: 3000,
		Requests: 1,
	}
	got := health.Assess(onCfg, recs, llmSt, 12_000)
	if !reflect.DeepEqual(base, got) {
		t.Fatalf("LLM state changed health report:\nbase=%+v\ngot =%+v", base, got)
	}
}
