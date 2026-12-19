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
