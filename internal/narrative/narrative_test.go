package narrative_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/narrative"
	"buddy/internal/shell/store"
)

func recs() []store.Sequenced {
	return []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 1}},
		{Seq: 3, Kind: "EffectPlanned", Event: core.EffectPlanned{ID: "e1", Path: "p", ContentHash: "h"}},
		{Seq: 4, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: true, Hash: "h"}},
		{Seq: 5, Kind: "NovelIgnored", Event: core.NovelIgnored{Hash: "x", Salience: 0.1}},
	}
}

// Every claim must cite at least one log position: prose is a view, never
// authority. An uncited claim is a bug.
func TestEveryClaimIsCited(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	n := narrative.Build(cfg, recs(), st)
	if len(n.Claims) == 0 {
		t.Fatal("no claims produced")
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("%d uncited claims: %+v", len(u), u)
	}
}

// Citations must point at real positions present in the log.
func TestCitationsAreValid(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	rs := recs()
	valid := map[uint64]bool{}
	for _, r := range rs {
		valid[r.Seq] = true
	}
	n := narrative.Build(cfg, rs, st)
	for _, c := range n.Claims {
		for _, s := range c.Cites {
			if !valid[s] {
				t.Errorf("claim %q cites nonexistent seq %d", c.Text, s)
			}
		}
	}
}

// The ignored-novelty claim must cite every log record it counts.
func TestNarrativeCitesAllIgnoredNovelties(t *testing.T) {
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "NovelIgnored", Event: core.NovelIgnored{Hash: "a", Salience: 0.1}},
		{Seq: 3, Kind: "NovelIgnored", Event: core.NovelIgnored{Hash: "b", Salience: 0.2}},
		{Seq: 4, Kind: "NovelIgnored", Event: core.NovelIgnored{Hash: "c", Salience: 0.3}},
	}
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if contains(c.Text, "let 3 novelty") {
			found = true
			if len(c.Cites) != 3 || c.Cites[0] != 2 || c.Cites[1] != 3 || c.Cites[2] != 4 {
				t.Fatalf("ignored claim cites = %v, want [2 3 4]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing ignored-novelty claim:\n%s", narrative.Render(n))
	}
}

// The narrative must reflect the log: one journal, one ignored novelty.
func TestNarrativeReflectsLog(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	out := narrative.Render(narrative.Build(cfg, recs(), st))
	for _, want := range []string{"I am buddy-n", "journalled 1", "let 1 novelty", "next I expect"} {
		if !contains(out, want) {
			t.Errorf("narrative missing %q:\n%s", want, out)
		}
	}
}

func contains(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// A log without a Genesis record must not make claims cited to a nonexistent
// seq 0: claims are only emitted with a real citation.
func TestNarrativeEmptyAndNoGenesisLogs(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "x"
	// empty log: no claims at all
	if n := narrative.Build(cfg, nil, st); len(n.Claims) != 0 {
		t.Fatalf("empty log should produce no claims, got %d", len(n.Claims))
	}
	// log that starts at seq 5 (no genesis in the window): any claim must cite a
	// real seq (5+), never 0.
	recs := []store.Sequenced{{Seq: 5, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 1}}}
	n := narrative.Build(cfg, recs, st)
	for _, c := range n.Claims {
		if len(c.Cites) == 0 {
			t.Errorf("uncited claim: %q", c.Text)
		}
		for _, s := range c.Cites {
			if s == 0 {
				t.Errorf("claim cites nonexistent seq 0: %q", c.Text)
			}
		}
	}
}

// A LogTruncated record yields a cited claim about the sanctioned cut.
func TestNarrativeMentionsLogTruncation(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "x"
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "x", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "LogTruncated", Event: core.LogTruncated{BytesRemoved: 42, ResumedAtSeq: 1}},
	}
	out := narrative.Render(narrative.Build(cfg, recs, st))
	if !contains(out, "torn tail") {
		t.Fatalf("narrative should mention the log truncation:\n%s", out)
	}
}

// Commitments are reported as cited claims with kept/broken totals.
func TestNarrativeMentionsCommitments(t *testing.T) {
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Committed", Event: core.Committed{Action: core.ActionNoticed, Target: "a", DeadlineS: 440}},
		{Seq: 3, Kind: "CommitmentKept", Event: core.CommitmentKept{Action: core.ActionNoticed, Target: "a"}},
		{Seq: 4, Kind: "Committed", Event: core.Committed{Action: core.ActionSelf, Target: "self", DeadlineS: 440}},
		{Seq: 5, Kind: "CommitmentBroken", Event: core.CommitmentBroken{Action: core.ActionSelf, Target: "self", Reason: "deadline"}},
	}
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.CommitmentsKept, st.CommitmentsBroken = 1, 1
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if contains(c.Text, "commitment(s): kept 1, broke 1") {
			found = true
			if len(c.Cites) != 1 || c.Cites[0] != 5 {
				t.Fatalf("commitment claim cites = %v, want [5]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing commitment claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

// Dreams are surfaced as a cited claim.
func TestNarrativeMentionsDreams(t *testing.T) {
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Dreamed", Event: core.Dreamed{Ts: 10, Refs: []core.Ref{{Hash: "h", Seq: 1}}}},
	}
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.Dreams = 1
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if contains(c.Text, "dreamed 1 time(s)") {
			found = true
			if len(c.Cites) != 1 || c.Cites[0] != 2 {
				t.Fatalf("dream claim cites = %v, want [2]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing dream claim:\n%s", narrative.Render(n))
	}
}

// Persistent goals are reported with the latest goal-change citation.
func TestNarrativeMentionsGoals(t *testing.T) {
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "GoalSet", Event: core.GoalSet{ID: "g-1", Text: "rest well", Provenance: "operator", Mutability: core.GoalMutabilityFixed}},
	}
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.Goals = []core.Goal{{ID: "g-1", Text: "rest well", Provenance: "operator", Mutability: core.GoalMutabilityFixed}}
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if contains(c.Text, "1 persistent goal(s)") && contains(c.Text, "rest well") {
			found = true
			if len(c.Cites) != 1 || c.Cites[0] != 2 {
				t.Fatalf("goal claim cites = %v, want [2]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing goal claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

// Unknown-outcome events are surfaced as cited claims, never dropped.
func TestNarrativeMentionsUnknownOutcome(t *testing.T) {
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "EffectPlanned", Event: core.EffectPlanned{ID: "e1", Path: "p", ContentHash: "h"}},
		{Seq: 3, Kind: "OutcomeUnknown", Event: core.OutcomeUnknown{ID: "e1", Path: "p", Reason: "outcome-unknown"}},
	}
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.OutcomesUnknown = 1
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if contains(c.Text, "1 unknown effect outcome(s)") {
			found = true
			if len(c.Cites) != 1 || c.Cites[0] != 3 {
				t.Fatalf("unknown outcome claim cites = %v, want [3]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("missing unknown-outcome claim:\n%s", narrative.Render(n))
	}
}

func TestNarrativeCountsEmptyEffectIDCompletions(t *testing.T) {
	cfg := config.Default()
	evs := []core.Event{
		core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"},
		core.EffectDone{ID: "", OK: true, Hash: "a"},
		core.EffectDone{ID: "", OK: true, Hash: "b"},
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: evs[0]},
		{Seq: 2, Kind: "EffectDone", Event: evs[1]},
		{Seq: 3, Kind: "EffectDone", Event: evs[2]},
	}
	out := narrative.Render(narrative.Build(cfg, rs, st))
	if !strings.Contains(out, "journalled 2 time(s)") || !strings.Contains(out, "most recent entry is logged at seq 3") {
		t.Fatalf("empty-ID completions must both count and cite the latest:\n%s", out)
	}
}

func TestNarrativeDoesNotDenyJournalsFromFoldedState(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.JournalCount = 3
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 1}},
	}
	out := narrative.Render(narrative.Build(cfg, rs, st))
	if strings.Contains(out, "I have not journalled anything yet") {
		t.Fatalf("folded JournalCount>0 must not be contradicted by pruned history:\n%s", out)
	}
}

func TestNarrativeDoesNotCiteNonDreamRecordAsDream(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.Dreams = 2
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 1}},
	}
	out := narrative.Render(narrative.Build(cfg, rs, st))
	if strings.Contains(out, "I dreamed") {
		t.Fatalf("state-only dream count must not cite an unrelated record:\n%s", out)
	}
}

func TestNarrativeDoesNotCiteUnrelatedGoalOrMemoryRecord(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.Goals = []core.Goal{{ID: "g-1", Text: "rest well", Provenance: "operator", Mutability: core.GoalMutabilityFixed}}
	st.Memories = []core.Memory{{ID: "m-1", Text: "sky", Provenance: "operator"}}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 1}},
	}
	out := narrative.Render(narrative.Build(cfg, rs, st))
	if strings.Contains(out, "persistent goal(s)") || strings.Contains(out, "latest goal change") ||
		strings.Contains(out, "persistent memory(ies)") || strings.Contains(out, "latest memory change") {
		t.Fatalf("state-only goal/memory count must not cite an unrelated record:\n%s", out)
	}
}

func TestNarrativeTerminalNextIsNone(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	for _, tc := range []struct {
		name string
		st   core.State
	}{
		{"dead", func() core.State { s := st; s.Dead = true; return s }()},
		{"halted", func() core.State { s := st; s.Mode = core.ModeHalt; return s }()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := narrative.Render(narrative.Build(cfg, recs(), tc.st))
			if !strings.Contains(out, "next I expect to none.") || strings.Contains(out, "next I expect to idle.") {
				t.Fatalf("terminal narrative must forecast none:\n%s", out)
			}
		})
	}
}

func TestNarrativeSanitizesIdentityAndKeepsRetainedSleepWakeCounts(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "id"
	st.SleepCount = 10
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "bad\nid", SoftIdentity: "soft\u2028id"}},
		{Seq: 2, Kind: "Slept", Event: core.Slept{Energy: 0.9}},
		{Seq: 3, Kind: "Wake", Event: core.Wake{Cause: core.CauseScheduled}},
	}
	n := narrative.Build(cfg, rs, st)
	rendered := narrative.Render(n)
	for _, line := range strings.Split(strings.TrimSuffix(rendered, "\n"), "\n") {
		if !strings.HasPrefix(line, "- ") || !strings.Contains(line, "[seq ") {
			t.Fatalf("identity control character broke claim formatting: %q", rendered)
		}
	}
	if !strings.Contains(rendered, "slept 1 time(s) and woken 1 time(s)") {
		t.Fatalf("sleep/wake counts mixed folded and retained windows:\n%s", rendered)
	}
}

func TestNarrativeSanitizesLineSeparators(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	st.Goals = []core.Goal{{ID: "g-1", Text: "rest\u2028well", Provenance: "operator", Mutability: core.GoalMutabilityFixed}}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "GoalSet", Event: core.GoalSet{ID: "g-1", Text: "rest\u2028well", Provenance: "operator", Mutability: core.GoalMutabilityFixed}},
	}
	out := narrative.Render(narrative.Build(cfg, rs, st))
	if strings.Contains(out, "\u2028") || !strings.Contains(out, "rest well") {
		t.Fatalf("goal text line separator not sanitized:\n%q", out)
	}
}

// A failed EffectDone marks its ID applied, mirroring the reducer: a later
// duplicate OK record for the same ID must not be counted/cited as a journal.
func TestNarrativeSkipsDuplicateOKAfterFailed(t *testing.T) {
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-n", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 1}},
		{Seq: 3, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: false, Reason: "disk"}},
		{Seq: 4, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: true, Hash: "h"}},
	}
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-n"
	out := narrative.Render(narrative.Build(cfg, rs, st))
	if contains(out, "journalled 1") {
		t.Fatalf("failed-then-duplicate-OK must not count as a journal:\n%s", out)
	}
}
