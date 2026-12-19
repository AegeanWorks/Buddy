package narrative_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/narrative"
	"buddy/internal/shell/store"
)

func TestNarrativeLLMThinkClaimCited(t *testing.T) {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "ThinkRequested", Event: core.ThinkRequested{ID: "t-0123456789abcdef", RequestTick: 1, DeadlineMs: 1000, NextDueAwakeS: 10}},
		{Seq: 3, Kind: "ThinkCompleted", Event: core.ThinkCompleted{ID: "t-0123456789abcdef", Recommendation: core.LLMRecommendationSelf, Confidence: 0.75, Reason: core.LLMReasonIdleAlignment, Model: "m", PromptSHA256: strings.Repeat("a", 64)}},
		{Seq: 4, Kind: "ThinkFailed", Event: core.ThinkFailed{ID: "t-0123456789abcdef", Failure: core.LLMFailureHTTP}},
	}
	st := core.NewState()
	st.LLM = &core.LLMState{Requests: 2, Completed: 1, Failed: 1}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "used the advisory model") {
			found = true
			if !strings.Contains(c.Text, "2 time(s): 1 completed, 1 failed") {
				t.Fatalf("unexpected think claim text: %q", c.Text)
			}
			if len(c.Cites) != 1 || c.Cites[0] != 4 {
				t.Fatalf("think claim cites = %v, want [4]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing think claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

func TestNarrativeSkipsThinkClaimWithoutRetainedEvents(t *testing.T) {
	cfg := config.Default()
	cfg.LLMEnabled = true
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
	}
	st := core.NewState()
	st.LLM = &core.LLMState{Requests: 5, Completed: 4, Failed: 1}
	out := narrative.Render(narrative.Build(cfg, rs, st))
	if strings.Contains(out, "used the advisory model") {
		t.Fatalf("think claim emitted without a retained think event cite:\n%s", out)
	}
}
