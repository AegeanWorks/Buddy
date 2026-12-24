package narrative_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/narrative"
	"buddy/internal/shell/store"
)

func TestNarrativeCitesWorldRequestsAndResults(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	gen := core.Genesis{OrganismID: "buddy-w", SoftIdentity: "curious"}
	hash := strings.Repeat("a", 64)
	id := "e-0123456789abcdef"
	req := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: hash}
	done := core.EffectDone{ID: id, OK: true, Path: "/w/workspace/requests/" + id + ".json", Hash: "h", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: hash}
	res := core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}
	evs := []core.Event{gen, req, done, res}
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "EffectRequested", Event: req},
		{Seq: 3, Kind: "EffectDone", Event: done},
		{Seq: 4, Kind: "WorldResult", Event: res},
	}
	n := narrative.Build(cfg, recs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited world claims: %+v", u)
	}
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I have journalled") {
			t.Fatalf("world-request EffectDone miscounted as journal: %q", c.Text)
		}
		if strings.Contains(c.Text, "workspace request(s)") {
			found = true
			if len(c.Cites) != 2 || c.Cites[0] != 3 || c.Cites[1] != 4 {
				t.Fatalf("world claim cites %v, want [3 4]", c.Cites)
			}
			for _, want := range []string{
				"I sent 1 workspace request(s) to the outside world",
				"received 1 result(s) (1 ok, 0 failed)",
				"0 request(s) await a result",
				"0 task(s) wait to be noticed",
				"my last result code is done",
				"logged at seq 4",
			} {
				if !strings.Contains(c.Text, want) {
					t.Fatalf("world claim missing %q: %q", want, c.Text)
				}
			}
		}
	}
	if !found {
		t.Fatalf("no world claim in narrative: %+v", n.Claims)
	}
}

func TestNarrativeMarksInvalidWorldState(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	gen := core.Genesis{OrganismID: "buddy-w", SoftIdentity: "curious"}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{gen})
	st.World = &core.WorldState{Pending: []core.WorldPending{{ID: "bad", TaskHash: "short"}}}
	res := core.WorldResult{RequestID: "e-0123456789abcdef", TaskHash: strings.Repeat("a", 64), OK: true, Code: "done"}
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "WorldResult", Event: res},
	}
	n := narrative.Build(cfg, recs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited world claims: %+v", u)
	}
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "world-adapter state") {
			found = true
			if !strings.Contains(c.Text, "invalid") {
				t.Fatalf("invalid world claim not guarded: %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("no invalid world claim: %+v", n.Claims)
	}
}

func TestNarrativeWorldPendingWithoutResult(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	gen := core.Genesis{OrganismID: "buddy-w", SoftIdentity: "curious"}
	hash := strings.Repeat("a", 64)
	id := "e-0123456789abcdef"
	done := core.EffectDone{ID: id, OK: true, Path: "/p", Hash: "h", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: hash}
	evs := []core.Event{gen, core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: hash}, done}
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "EffectRequested", Event: evs[1]},
		{Seq: 3, Kind: "EffectDone", Event: done},
	}
	n := narrative.Build(cfg, recs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited world claims: %+v", u)
	}
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "workspace request(s)") {
			found = true
			if !strings.Contains(c.Text, "1 request(s) await a result") || !strings.Contains(c.Text, "0 task(s) wait to be noticed") ||
				!strings.Contains(c.Text, "last result code is none") {
				t.Fatalf("pending world claim = %q", c.Text)
			}
			if len(c.Cites) != 1 || c.Cites[0] != 3 {
				t.Fatalf("pending world claim cites %v, want [3]", c.Cites)
			}
		}
	}
	if !found {
		t.Fatalf("no pending world claim: %+v", n.Claims)
	}
}

func TestNarrativeWorldEmptyStateHasNoFabricatedClaim(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	gen := core.Genesis{OrganismID: "buddy-w", SoftIdentity: "curious"}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "Halted", Event: core.Halted{Reason: core.HaltCaps}},
	}
	st := core.NewState()
	st.World = &core.WorldState{} // e.g. created by halt requeue path without world records
	n := narrative.Build(cfg, rs, st)
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "world record") || strings.Contains(c.Text, "outside world") {
			t.Fatalf("fabricated world claim with no world records: %q (cites %v)", c.Text, c.Cites)
		}
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}

func TestNarrativeUnknownAdapterNameNotHardcodedWorkspace(t *testing.T) {
	cfg := config.Default() // no adapter configured
	gen := core.Genesis{OrganismID: "buddy-w", SoftIdentity: "curious"}
	hash := strings.Repeat("a", 64)
	done := core.EffectDone{ID: "e-0123456789abcdef", OK: true, Path: "/p", Hash: "h", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: hash}
	rs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "EffectDone", Event: done},
	}
	st := core.NewState()
	n := narrative.Build(cfg, rs, st)
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "outside world") {
			found = true
			if !strings.Contains(c.Text, "I sent 1 unknown request(s) to the outside world") {
				t.Fatalf("adapter name hardcoded in world claim: %q", c.Text)
			}
			if strings.Contains(c.Text, "workspace") {
				t.Fatalf("world claim hardcoded workspace: %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("missing world claim:\n%s", narrative.Render(n))
	}
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited claims: %+v", u)
	}
}
