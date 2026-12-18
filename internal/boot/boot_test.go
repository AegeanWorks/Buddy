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
	check := func(path, hash string) (bool, bool) { return path == "/j/e2.md" && hash == "h2", false }
	out, _ := boot.RecoverOrphans(events, check)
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
	out, _ := boot.RecoverOrphans([]core.Event{core.Tick{Ts: 1, Dt: 1}}, nil)
	if len(out) != 0 {
		t.Fatalf("expected none, got %d", len(out))
	}
}

// Recovery events must be emitted in a deterministic (sorted-by-ID) order, because
// their seq positions depend on the order and replay has to be identical.
func TestRecoverOrphansDeterministicOrder(t *testing.T) {
	events := []core.Event{
		core.EffectPlanned{ID: "e-0000000000000003", Path: "/j/3", ContentHash: "h3"},
		core.EffectPlanned{ID: "e-0000000000000001", Path: "/j/1", ContentHash: "h1"},
		core.EffectPlanned{ID: "e-0000000000000002", Path: "/j/2", ContentHash: "h2"},
	}
	first, _ := boot.RecoverOrphans(events, func(string, string) (bool, bool) { return false, false })
	for i := 0; i < 20; i++ {
		again, _ := boot.RecoverOrphans(events, func(string, string) (bool, bool) { return false, false })
		for j := range first {
			if first[j].(core.EffectDone).ID != again[j].(core.EffectDone).ID {
				t.Fatalf("recovery order is not deterministic: %v vs %v", first, again)
			}
		}
	}
	if got := first[0].(core.EffectDone).ID; got != "e-0000000000000001" {
		t.Fatalf("expected sorted order starting at ...0001, got %s", got)
	}
}

// Recovered (OK) orphan records must precede orphaned failures so a recovered
// journal is applied before a failure halts the organism.
func TestRecoverOrphansOrdersOKBeforeFailures(t *testing.T) {
	events := []core.Event{
		core.EffectPlanned{ID: "e1", Path: "/j/e1.md", ContentHash: "h1"}, // orphan (sorts first)
		core.EffectPlanned{ID: "e9", Path: "/j/e9.md", ContentHash: "h9"}, // recovered
	}
	check := func(path, hash string) (bool, bool) { return path == "/j/e9.md" && hash == "h9", false }
	out, _ := boot.RecoverOrphans(events, check)
	if len(out) != 2 {
		t.Fatalf("expected 2 events, got %d", len(out))
	}
	if d0, ok := out[0].(core.EffectDone); !ok || !d0.OK {
		t.Fatalf("recovered record must come first, got %+v", out[0])
	}
	if d1, ok := out[1].(core.EffectDone); !ok || d1.OK {
		t.Fatalf("orphaned record must come last, got %+v", out[1])
	}
}
