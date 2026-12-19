package think

import (
	"encoding/json"
	"strings"
	"testing"

	"buddy/internal/core"
)

func TestBuildPromptGoldenDigest(t *testing.T) {
	st := core.NewState()
	st.OrganismID = "buddy-golden"
	st.Stage = core.StageAwakeExploring
	st.Energy.Deficit = 0.25
	st.Curiosity.Deficit = 0.5
	st.AwakeSeconds = 30
	st.LivedSeconds = 30
	st.IdleSeconds = 5
	st.IdleWindowS = 180
	st.TickCount = 12
	st.SleepCount = 1
	st.JournalCount = 2
	st.PredHits = 3
	st.PredMisses = 1
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "self"
	st.Goals = []core.Goal{{ID: "g-1", Text: "stay curious", Provenance: "operator", Mutability: core.GoalMutabilityFixed}}
	st.Memories = []core.Memory{{ID: "m-1", Text: "a calm note", Provenance: "operator"}}
	p, err := BuildPrompt(st)
	if err != nil {
		t.Fatalf("BuildPrompt: %v", err)
	}
	const want = "43bb8722b77b94e039ae3ecc12e9d8757eeef7f44d759da41689151f00bd9e5e"
	if got := PromptDigest(p); got != want {
		t.Fatalf("PromptDigest = %s, want golden %s\nprompt=%s", got, want, p)
	}
}

func TestBuildPromptStripsControlsAndCapsText(t *testing.T) {
	st := core.NewState()
	st.OrganismID = "buddy-ctrl\x00"
	st.Stage = "awake\x1f.exploring"
	st.Goals = []core.Goal{{
		ID: "g-1", Mutability: core.GoalMutabilityFixed,
		Text: "alpha\n\x00\x07\u202ebeta\u2028gamma\xff" + strings.Repeat("z", core.GoalTextMaxRunes+50),
	}}
	st.Memories = []core.Memory{{
		ID: "m-1", Text: strings.Repeat("m", core.MemoryTextMaxRunes+80),
	}}
	p, err := BuildPrompt(st)
	if err != nil {
		t.Fatalf("BuildPrompt: %v", err)
	}
	raw := string(p)
	for _, bad := range []string{"\x00", "\x07", "\x1f", "\u2028", "\u202e", "\xff", `\u0000`, `\u0007`, `\u2028`, `\u202e`} {
		if strings.Contains(raw, bad) {
			t.Fatalf("prompt leaked control sequence %q: %s", bad, raw)
		}
	}
	var doc promptDocument
	if err := json.Unmarshal(p, &doc); err != nil {
		t.Fatalf("prompt JSON: %v", err)
	}
	if len(doc.Goals) != 1 {
		t.Fatalf("goals = %+v", doc.Goals)
	}
	if !strings.HasPrefix(doc.Goals[0].Text, "alpha beta gamma") {
		t.Fatalf("control normalization = %q", doc.Goals[0].Text)
	}
	if len([]rune(doc.Goals[0].Text)) > core.GoalTextMaxRunes {
		t.Fatalf("goal text runes = %d > %d", len([]rune(doc.Goals[0].Text)), core.GoalTextMaxRunes)
	}
	if len(doc.Memories) != 1 || len([]rune(doc.Memories[0].Text)) > core.MemoryTextMaxRunes {
		t.Fatalf("memory cap = %+v", doc.Memories)
	}
	if strings.Contains(raw, "buddy-ctrl") == false {
		t.Fatalf("organism id lost: %s", raw)
	}
}
