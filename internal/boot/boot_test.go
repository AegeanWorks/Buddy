package boot_test

import (
	"testing"

	"buddy/internal/boot"
	"buddy/internal/core"
)

func TestRecoverOrphans(t *testing.T) {
	events := []core.Event{
		core.EffectPlanned{ID: "e1", Path: "/j/e1.md", ContentHash: "h1"},
		core.EffectDone{ID: "e1", OK: true, Hash: "h1"},                   // done: skip
		core.EffectPlanned{ID: "e2", Path: "/j/e2.md", ContentHash: "h2"}, // file exists, matches
		core.EffectPlanned{ID: "e3", Path: "/j/e3.md", ContentHash: "h3"}, // file missing
	}
	check := func(path, hash string) bool { return path == "/j/e2.md" && hash == "h2" }
	out := boot.RecoverOrphans(events, check)
	if len(out) != 2 {
		t.Fatalf("expected 2 recovery events, got %d: %+v", len(out), out)
	}
	byID := map[string]core.EffectDone{}
	for _, e := range out {
		byID[e.(core.EffectDone).ID] = e.(core.EffectDone)
	}
	if d := byID["e2"]; !d.OK || d.Reason != "recovered" {
		t.Errorf("e2 should be recovered, got %+v", d)
	}
	if d := byID["e3"]; d.OK || d.Reason != "orphaned" {
		t.Errorf("e3 should be orphaned, got %+v", d)
	}
	if _, ok := byID["e1"]; ok {
		t.Error("e1 already done, must not be reconciled")
	}
}

func TestRecoverNoPlans(t *testing.T) {
	out := boot.RecoverOrphans([]core.Event{core.Tick{Ts: 1, Dt: 1}}, nil)
	if len(out) != 0 {
		t.Fatalf("expected none, got %d", len(out))
	}
}
