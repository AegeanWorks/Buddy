package selfmodel_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/selfmodel"
)

func actionLoopSelfCfg() config.Config {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	cfg.LLMActionLoop = true
	return cfg
}

func TestRenderPolicyActionLoop(t *testing.T) {
	cfg := actionLoopSelfCfg()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-loop", SoftIdentity: "curious"}})
	f := selfmodel.Describe(cfg, st, 2)
	if !f.LLMActionLoop || f.LLMPolicyApplied != 0 || f.LLMPolicyRejected != 0 {
		t.Fatalf("baseline policy facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "policy: action_loop=true applied=0 rejected=0 last=none->none (none)") {
		t.Fatalf("baseline policy render missing:\n%s", out)
	}

	st.LLM = &core.LLMState{
		Requests:           2,
		Completed:          1,
		LastRecommendation: core.LLMRecommendationMove,
		LastConfidence:     0.8,
		LastReason:         core.LLMReasonHunger,
		LastModel:          "m",
		PolicyApplied:      2,
		PolicyRejected:     1,
		LastPolicyProposal: core.LLMRecommendationMove,
		LastPolicyAction:   core.LLMRecommendationMove,
		LastPolicyReason:   core.PolicyReasonOK,
	}
	f = selfmodel.Describe(cfg, st, 5)
	if f.LLMPolicyApplied != 2 || f.LLMPolicyRejected != 1 || f.LLMPolicyProposal != core.LLMRecommendationMove ||
		f.LLMPolicyAction != core.LLMRecommendationMove || f.LLMPolicyReason != core.PolicyReasonOK {
		t.Fatalf("policy facts = %+v", f)
	}
	out = selfmodel.Render(f, cfg)
	if !strings.Contains(out, "policy: action_loop=true applied=2 rejected=1 last=move->move (ok)") {
		t.Fatalf("policy render missing activity line:\n%s", out)
	}
}

func TestRenderPolicyHiddenForAdvisoryOrganisms(t *testing.T) {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-adv", SoftIdentity: "curious"}})
	f := selfmodel.Describe(cfg, st, 2)
	if f.LLMActionLoop {
		t.Fatal("advisory organism reported action_loop=true")
	}
	out := selfmodel.Render(f, cfg)
	if strings.Contains(out, "policy:") {
		t.Fatalf("advisory organism rendered a policy line:\n%s", out)
	}
}
