package narrative_test

import (
	"math"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/narrative"
	"buddy/internal/shell/store"
)

func TestNarrativeCitesHabitatActions(t *testing.T) {
	cfg := config.Default()
	cfg.HabitatEnabled = true
	gen := core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{gen})
	move := core.HabitatAction{Action: habitat.ActionMove}
	st, _, _ = core.Reduce(cfg, st, []core.Event{move})
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: gen},
		{Seq: 2, Kind: "HabitatAction", Event: move},
	}
	n := narrative.Build(cfg, recs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited habitat claims: %+v", u)
	}
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "habitat action") {
			found = true
			if len(c.Cites) != 1 || c.Cites[0] != 2 {
				t.Fatalf("habitat claim cites %v, want [2]", c.Cites)
			}
			if !strings.Contains(c.Text, "grove") {
				t.Fatalf("habitat claim missing current place: %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("no habitat claim in narrative: %+v", n.Claims)
	}
}

func TestNarrativeMarksInvalidHabitatState(t *testing.T) {
	cfg := config.Default()
	cfg.HabitatEnabled = true
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}})
	st.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: math.NaN(), Carrying: 99}
	move := core.HabitatAction{Action: habitat.ActionMove}
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "HabitatAction", Event: move},
	}
	n := narrative.Build(cfg, recs, st)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited habitat claims: %+v", u)
	}
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "habitat") {
			found = true
			if !strings.Contains(c.Text, "invalid") || strings.Contains(c.Text, "NaN") {
				t.Fatalf("invalid habitat claim not guarded: %q", c.Text)
			}
		}
	}
	if !found {
		t.Fatalf("no invalid habitat claim: %+v", n.Claims)
	}
}

func TestNarrativeHabitatNilAndZeroCount(t *testing.T) {
	cfg := config.Default()
	cfg.HabitatEnabled = true
	move := core.HabitatAction{Action: habitat.ActionMove}
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}},
		{Seq: 2, Kind: "HabitatAction", Event: move},
	}

	nilState, _, _ := core.Reduce(config.Default(), core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}})
	if nilState.Habitat != nil {
		t.Fatalf("fixture expected nil habitat: %+v", nilState.Habitat)
	}
	n := narrative.Build(cfg, recs, nilState)
	if u := n.Uncited(); len(u) != 0 {
		t.Fatalf("uncited nil-habitat claims: %+v", u)
	}
	found := false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I performed 1 habitat action(s)") && !strings.Contains(c.Text, "carrying") {
			found = true
		}
	}
	if !found {
		t.Fatalf("nil-habitat narrative claim missing: %+v", n.Claims)
	}

	zeroState, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}})
	n = narrative.Build(cfg, recs, zeroState)
	found = false
	for _, c := range n.Claims {
		if strings.Contains(c.Text, "I performed 1 habitat action(s)") && strings.Contains(c.Text, "hunger 0.35") {
			found = true
		}
	}
	if !found {
		t.Fatalf("zero-count habitat narrative claim missing: %+v", n.Claims)
	}
}
