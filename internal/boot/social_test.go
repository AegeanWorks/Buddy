package boot_test

import (
	"testing"

	"buddy/internal/boot"
	"buddy/internal/core"
)

func TestRecoverLeaseOnlyWithoutPlanIsUnknown(t *testing.T) {
	rec := boot.RecoverOrphansWithLeases(nil, func(string, string) (bool, bool) { return false, false }, nil, []string{"e-00000000000000bb"})
	if !rec.Unknown || len(rec.Events) != 1 {
		t.Fatalf("lease-only effect must surface unknown: %+v", rec)
	}
	u, ok := rec.Events[0].(core.OutcomeUnknown)
	if !ok || u.ID != "e-00000000000000bb" || u.Reason != "missing-plan" {
		t.Fatalf("unexpected recovery event: %+v", rec.Events[0])
	}
}

func TestRecoverStartedWithoutPlanIsUnknown(t *testing.T) {
	events := []core.Event{
		core.EffectStarted{ID: "e-00000000000000aa"},
	}
	rec := boot.RecoverOrphansEx(events, func(string, string) (bool, bool) { return false, false }, nil)
	if !rec.Unknown || len(rec.Events) != 1 {
		t.Fatalf("started without plan must surface unknown: %+v", rec)
	}
	u, ok := rec.Events[0].(core.OutcomeUnknown)
	if !ok || u.ID != "e-00000000000000aa" || u.Reason != "missing-plan" {
		t.Fatalf("unexpected recovery event: %+v", rec.Events[0])
	}
}

// Recovered/orphaned completed effects carry their Type/To through boot
// reconciliation so a write-message reply folds as a social send, not a journal.
func TestRecoverOrphansCarriesEffectTypeAndTo(t *testing.T) {
	events := []core.Event{
		core.EffectPlanned{ID: "e1", Type: "write-message", To: "peer-a", Path: "/m/e1.json", ContentHash: "h1"},
		core.EffectPlanned{ID: "e2", Type: "write-message", To: "peer-b", Path: "/m/e2.json", ContentHash: "h2"},
	}
	check := func(path, hash string) (bool, bool) { return path == "/m/e1.json" && hash == "h1", false }
	rec := boot.RecoverOrphansEx(events, check, nil)
	if len(rec.Events) != 2 {
		t.Fatalf("expected 2 recovery events, got %+v", rec.Events)
	}
	seen := map[string]core.EffectDone{}
	for _, e := range rec.Events {
		d := e.(core.EffectDone)
		seen[d.ID] = d
	}
	if d := seen["e1"]; !d.OK || d.Type != "write-message" || d.To != "peer-a" {
		t.Fatalf("recovered effect lost metadata: %+v", d)
	}
	if d := seen["e2"]; d.OK || d.Type != "write-message" || d.To != "peer-b" {
		t.Fatalf("orphaned effect lost metadata: %+v", d)
	}
}
