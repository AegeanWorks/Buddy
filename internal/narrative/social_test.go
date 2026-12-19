package narrative_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/narrative"
	"buddy/internal/shell/store"
)

func TestNarrativeMentionsSocialWithoutCountingReplyAsJournal(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-s"
	st.SocialReceived = 1
	st.SocialSent = 1
	st.JournalCount = 1
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-s", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Perceived", Event: core.Perceived{Source: "social", From: "peer-a", Hash: "h1", IsNovel: true}},
		{Seq: 3, Kind: "EffectDone", Event: core.EffectDone{ID: "e-1", OK: true, Hash: "mh", Type: "write-message", To: "peer-a"}},
		{Seq: 4, Kind: "EffectDone", Event: core.EffectDone{ID: "e-2", OK: true, Hash: "jh"}},
	}
	n := narrative.Build(cfg, rs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
	out := narrative.Render(n)
	if !strings.Contains(out, "received 1 social message(s) and sent 1 reply(ies)") {
		t.Fatalf("social claim missing:\n%s", out)
	}
	if !strings.Contains(out, "journalled 1 time(s)") {
		t.Fatalf("reply must not count as a journal:\n%s", out)
	}
	if strings.Contains(out, "journalled 2 time(s)") {
		t.Fatalf("reply was double-counted as journal:\n%s", out)
	}
}

func TestNarrativeSocialCountsWithoutRecordsStayCited(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-s"
	st.SocialReceived = 3
	st.SocialSent = 2
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-s", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1, Dt: 1}},
	}
	n := narrative.Build(cfg, rs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("social count without records produced uncited claim: %+v", u)
	}
	if strings.Contains(narrative.Render(n), "social message(s)") {
		t.Fatalf("social claim without any social record should be omitted:\n%s", narrative.Render(n))
	}
}

func TestNarrativeMentionsMemoriesAndForgetting(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-m"
	st.Memories = []core.Memory{{ID: "m-1", Text: "the sky is blue", Provenance: "operator"}}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-m", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "Remembered", Event: core.Remembered{ID: "m-1", Text: "the sky is blue", Provenance: "operator"}},
		{Seq: 3, Kind: "Forgotten", Event: core.Forgotten{ID: "m-0"}},
	}
	n := narrative.Build(cfg, rs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
	out := narrative.Render(n)
	if !strings.Contains(out, "I hold 1 persistent memory(ies): the sky is blue (operator)") {
		t.Fatalf("memory claim missing:\n%s", out)
	}
	// With active memories empty but history present, narrative says none active.
	st2 := core.NewState()
	st2.OrganismID = "buddy-m"
	out2 := narrative.Render(narrative.Build(cfg, rs, st2))
	if !strings.Contains(out2, "I hold no active memories; the last memory change is logged at seq 3.") {
		t.Fatalf("forgotten memory claim missing:\n%s", out2)
	}
}
