package selfmodel_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/selfmodel"
)

func TestRenderPlanAndPolicyEffect(t *testing.T) {
	cfg := actionLoopSelfCfg()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-plan", SoftIdentity: "curious"}})
	st.LLM = &core.LLMState{
		PolicyApplied:      2,
		PolicyRejected:     1,
		LastPolicyProposal: core.LLMRecommendationSelf,
		LastPolicyAction:   core.LLMRecommendationSelf,
		LastPolicyReason:   core.PolicyReasonOK,
		LastPolicyEffect:   "write-journal",
	}
	st.Plan = &core.Plan{
		ID: "p-0123456789abcdef", ThinkID: "t-0123456789abcdef", GoalID: "g-learn",
		Steps: []string{core.LLMRecommendationSelf, core.PolicyActionWait}, Next: 1,
		CreatedTick: 1, UpdatedTick: 2,
	}
	f := selfmodel.Describe(cfg, st, 5)
	if !f.PlanActive || f.PlanInvalid || f.PlanID != "p-0123456789abcdef" || f.PlanGoalID != "g-learn" ||
		f.PlanNext != 1 || f.PlanTotal != 2 || len(f.PlanSteps) != 2 || f.LLMPolicyEffect != "write-journal" {
		t.Fatalf("plan/policy facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "policy: action_loop=true applied=2 rejected=1 last=self->self (ok effect=write-journal)") {
		t.Fatalf("policy effect render missing:\n%s", out)
	}
	if !strings.Contains(out, "plan: id=p-0123456789abcdef goal=g-learn next=1/2 steps=self,wait") {
		t.Fatalf("plan render missing:\n%s", out)
	}

	// Policy render without effect keeps the original suffix shape.
	st.LLM.LastPolicyEffect = ""
	out = selfmodel.Render(selfmodel.Describe(cfg, st, 5), cfg)
	if !strings.Contains(out, "last=self->self (ok)") || strings.Contains(out, "effect=") {
		t.Fatalf("policy render without effect = \n%s", out)
	}

	// No plan and no action loop → no plan/policy lines.
	plainCfg := config.Default()
	plain := selfmodel.Describe(plainCfg, core.NewState(), 1)
	plainOut := selfmodel.Render(plain, plainCfg)
	if strings.Contains(plainOut, "plan:") || strings.Contains(plainOut, "policy:") {
		t.Fatalf("plain organism rendered plan/policy:\n%s", plainOut)
	}
}

func TestRenderInvalidPlan(t *testing.T) {
	cfg := actionLoopSelfCfg()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-plan", SoftIdentity: "curious"}})
	st.Plan = &core.Plan{ID: "bad", ThinkID: "bad", Steps: []string{core.LLMRecommendationSelf}, Next: 9, CreatedTick: 0, UpdatedTick: 0}
	f := selfmodel.Describe(cfg, st, 2)
	if !f.PlanActive || !f.PlanInvalid {
		t.Fatalf("invalid plan facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "plan: invalid") || strings.Contains(out, "steps=") {
		t.Fatalf("invalid plan render not guarded:\n%s", out)
	}
}

func TestRenderWorldAdapterNameHTTP(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterHTTP
	st := core.NewState()
	st.OrganismID = "buddy-http"
	st.World = &core.WorldState{Submitted: 1}
	f := selfmodel.Describe(cfg, st, 2)
	if !f.WorldEnabled || f.WorldAdapter != config.WorldAdapterHTTP {
		t.Fatalf("world adapter facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "world: adapter=http submitted=1 results=0 ok=0 failed=0 pending=0 queued=0 last_code=none") {
		t.Fatalf("http world render missing:\n%s", out)
	}
}

func TestRenderWorldUnknownAdapterName(t *testing.T) {
	cfg := config.Default() // no adapter configured
	st := core.NewState()
	st.OrganismID = "buddy-noadapter"
	st.World = &core.WorldState{Submitted: 1}
	f := selfmodel.Describe(cfg, st, 2)
	if !f.WorldEnabled || f.WorldAdapter != "" {
		t.Fatalf("world adapter facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "world: adapter=unknown submitted=1 results=0 ok=0 failed=0 pending=0 queued=0 last_code=none") {
		t.Fatalf("unknown adapter world render missing:\n%s", out)
	}
}
