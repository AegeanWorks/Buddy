package selfmodel_test

import (
	"math"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/selfmodel"
)

func TestRenderLLMThinkSurfaces(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-llm"
	outDisabled := selfmodel.Render(selfmodel.Describe(cfg, st, 3), cfg)
	if strings.Contains(outDisabled, "think:") {
		t.Fatalf("LLM-disabled render must stay unchanged:\n%s", outDisabled)
	}

	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 300
	cfg.LLMTimeoutMs = 15000
	st.LLM = &core.LLMState{
		Requests: 3, Completed: 2, Failed: 1,
		LastRecommendation: core.LLMRecommendationSelf,
		LastConfidence:     0.72,
		LastReason:         core.LLMReasonIdleAlignment,
		LastModel:          "local-model",
	}
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 4), cfg)
	for _, want := range []string{
		"think: 3 request(s), 2 completed, 1 failed, 0 timeout(s), 0 ignored",
		"last advice: self (0.72, idle_alignment; model local-model)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("LLM self render missing %q:\n%s", want, out)
		}
	}

	st.LLM.Pending = true
	outPending := selfmodel.Render(selfmodel.Describe(cfg, st, 4), cfg)
	if !strings.Contains(outPending, "advice pending") {
		t.Fatalf("pending render missing advice pending:\n%s", outPending)
	}
}

func TestRenderLLMNonFiniteConfidenceSanitized(t *testing.T) {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 300
	cfg.LLMTimeoutMs = 15000
	st := core.NewState()
	st.OrganismID = "buddy-llm"
	st.LLM = &core.LLMState{
		Completed: 1, LastRecommendation: core.LLMRecommendationWait,
		LastConfidence: math.NaN(), LastReason: core.LLMReasonOther, LastModel: "local\u202e",
	}
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 1), cfg)
	if strings.Contains(out, "\u202e") {
		t.Fatalf("format control leaked:\n%s", out)
	}
	if strings.Contains(out, "NaN") || !strings.Contains(out, "unknown") {
		t.Fatalf("non-finite confidence not sanitized:\n%s", out)
	}
}
