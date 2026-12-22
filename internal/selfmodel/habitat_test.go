package selfmodel_test

import (
	"math"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/selfmodel"
)

func TestRenderHabitat(t *testing.T) {
	cfg := config.Default()
	cfg.HabitatEnabled = true
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}})
	f := selfmodel.Describe(cfg, st, 2)
	if !f.HabitatEnabled || f.HabitatPlace != "den" || f.HabitatNext != "move" {
		t.Fatalf("habitat facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	for _, want := range []string{"habitat: place=den", "grove_yield=2", "next=move"} {
		if !strings.Contains(out, want) {
			t.Fatalf("habitat render missing %q:\n%s", want, out)
		}
	}
	off := selfmodel.Render(selfmodel.Describe(config.Default(), core.NewState(), 1), config.Default())
	if strings.Contains(off, "habitat:") {
		t.Fatalf("disabled habitat rendered a habitat line:\n%s", off)
	}
}

func TestRenderInvalidHabitat(t *testing.T) {
	cfg := config.Default()
	cfg.HabitatEnabled = true
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-h", SoftIdentity: "curious"}})
	st.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: math.NaN(), Carrying: habitat.CarryCap + 1}
	f := selfmodel.Describe(cfg, st, 2)
	if !f.HabitatInvalid {
		t.Fatalf("invalid habitat facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "habitat: invalid") || strings.Contains(out, "place=") || strings.Contains(out, "NaN") {
		t.Fatalf("invalid habitat render not guarded:\n%s", out)
	}
}
