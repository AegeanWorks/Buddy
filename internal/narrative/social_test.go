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
