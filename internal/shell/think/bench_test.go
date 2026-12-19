package think

import (
	"testing"

	"buddy/internal/core"
)

func BenchmarkBuildPrompt(b *testing.B) {
	st := core.NewState()
	st.OrganismID = "buddy-bench"
	st.Stage = core.StageAwakeExploring
	st.TickCount = 100
	st.AwakeSeconds = 50
	st.JournalCount = 3
	st.Goals = []core.Goal{{ID: "g-1", Text: "keep learning", Provenance: "operator", Mutability: core.GoalMutabilityFixed}}
	st.Memories = []core.Memory{{ID: "m-1", Text: "a note about the world", Provenance: "operator"}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if _, err := BuildPrompt(st); err != nil {
			b.Fatal(err)
		}
	}
}
