package think

import (
	"encoding/json"
	"strings"
	"testing"

	"buddy/internal/core"
)

func TestBuildPromptNormalizesBeforeRedacting(t *testing.T) {
	st := core.NewState()
	st.Goals = []core.Goal{
		{ID: "g-1", Mutability: core.GoalMutabilityFixed, Text: "pass\u200bword=supersecretvalue"},
		{ID: "g-2", Mutability: core.GoalMutabilityFixed, Text: "password\u2028=anothersecret"},
	}
	st.Memories = []core.Memory{
		{ID: "m-1", Text: "api\u200e_key: \"super secret value\""},
		{ID: "m-2", Text: "api_key: \"hunter2 and more"},
	}
	p, err := BuildPrompt(st)
	if err != nil {
		t.Fatalf("BuildPrompt: %v", err)
	}
	raw := string(p)
	for _, leaked := range []string{"supersecretvalue", "anothersecret", "super secret value", "hunter2", "and more", "password=", "api_key"} {
		if strings.Contains(raw, leaked) {
			t.Fatalf("prompt leaked %q after Unicode normalization: %s", leaked, raw)
		}
	}
	if strings.Count(raw, "[REDACTED]") < 4 {
		t.Fatalf("expected four redactions, got: %s", raw)
	}
	var doc promptDocument
	if err := json.Unmarshal(p, &doc); err != nil {
		t.Fatalf("prompt JSON: %v", err)
	}
}
