package selfmodel_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/selfmodel"
)

func TestRenderSocialLine(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Peers = []core.Peer{{ID: "peer-a", Received: 2, Sent: 1, LastSeq: 4}}
	st.SocialReceived = 2
	st.SocialSent = 1
	f := selfmodel.Describe(cfg, st, 10)
	if len(f.Peers) != 1 || f.SocialReceived != 2 || f.SocialSent != 1 {
		t.Fatalf("social facts not described: %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "social: 1 peer(s), received 2, sent 1") {
		t.Fatalf("self render missing social line:\n%s", out)
	}
	st2 := core.NewState()
	if out2 := selfmodel.Render(selfmodel.Describe(cfg, st2, 1), cfg); strings.Contains(out2, "social:") {
		t.Fatalf("fresh self should not show social line:\n%s", out2)
	}
}

func TestRenderSanitizesFieldsFractionalDurationsAndTerminalNext(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "bad\nid"
	st.SoftIdentity = "line\u2028break"
	st.LivedSeconds = 1.9
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "h\nx"
	st.Mode = core.ModeHalt
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 1), cfg)
	if strings.Contains(out, "bad\nid") || strings.Contains(out, "line\u2028break") || strings.Contains(out, "h\nx") {
		t.Fatalf("raw control/line-separator characters survived render:\n%q", out)
	}
	if !strings.Contains(out, "Buddy bad id (line break)") {
		t.Fatalf("sanitized identity missing:\n%s", out)
	}
	if !strings.Contains(out, "lived: 0 ticks (~2s)") {
		t.Fatalf("fractional duration not rounded correctly:\n%s", out)
	}
	if !strings.Contains(out, "next:  none") {
		t.Fatalf("halted state must render no next action:\n%s", out)
	}
}

func TestRenderMemories(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Memories = []core.Memory{{ID: "m-1", Text: "the sky is blue\nreally", Provenance: "operator"}}
	f := selfmodel.Describe(cfg, st, 1)
	if len(f.Memories) != 1 {
		t.Fatalf("memories not described: %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "memory: the sky is blue really (operator)") {
		t.Fatalf("self render missing memory line:\n%s", out)
	}
	st.Memories[0].Text = "mutated"
	if f.Memories[0].Text != "the sky is blue\nreally" {
		t.Fatal("Describe must copy Memories, not alias state")
	}
}
