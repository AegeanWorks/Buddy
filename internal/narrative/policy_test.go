package narrative_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/narrative"
	"buddy/internal/shell/store"
)

func actionLoopNarrativeCfg() config.Config {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	cfg.LLMActionLoop = true
	return cfg
}

func TestNarrativeScriptsPolicyDecisionClaim(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	gen := core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "ThinkRequested", Event: core.ThinkRequested{ID: "t-0123456789abcdef", RequestTick: 1, DeadlineMs: 1000, NextDueAwakeS: 10}},
		{Seq: 3, Kind: "ThinkCompleted", Event: core.ThinkCompleted{ID: "t-0123456789abcdef", Recommendation: core.LLMRecommendationSelf, Confidence: 0.8, Reason: core.LLMReasonIdleAlignment, Model: "m", PromptSHA256: strings.Repeat("a", 64)}},
		{Seq: 4, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Applied: true, Reason: core.PolicyReasonOK}},
		{Seq: 5, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationMove, Applied: false, Reason: core.PolicyReasonLowConfidence}},
	}
	st := core.NewState()
	st.LLM = &core.LLMState{PolicyApplied: 1, PolicyRejected: 1, LastPolicyProposal: core.LLMRecommendationMove, LastPolicyReason: core.PolicyReasonLowConfidence}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "applied model advice") {
			found = true
			if !strings.Contains(c.Text, "choose an action 1 time(s) and rejected or declined 1 proposal(s)") {
				t.Fatalf("policy claim text = %q", c.Text)
			}
			if !strings.Contains(c.Text, "move -> none (low_confidence) at seq 5") {
				t.Fatalf("policy claim latest = %q", c.Text)
			}
			if len(c.Cites) != 2 || c.Cites[0] != 4 || c.Cites[1] != 5 {
				t.Fatalf("policy claim cites = %v, want [4 5]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing policy claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

func TestNarrativePolicyCountsFromRecordsFallback(t *testing.T) {
	cfg := actionLoopNarrativeCfg()
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "PolicyDecision", Event: core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationRest, Action: core.LLMRecommendationRest, Applied: true, Reason: core.PolicyReasonOK}},
	}
	st := core.NewState()
	st.LLM = &core.LLMState{}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "applied model advice") {
			found = true
			if !strings.Contains(c.Text, "choose an action 1 time(s) and rejected or declined 0 proposal(s)") ||
				!strings.Contains(c.Text, "rest -> rest (ok) at seq 2") {
				t.Fatalf("fallback policy claim = %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("missing fallback policy claim:\n%s", narrative.Render(n))
	}
}
