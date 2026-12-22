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

// Recovered/orphaned world requests carry TaskHash so the folded World state
// records the same pending request a live EffectDone would.
func TestRecoverOrphansCarriesWorldTaskHash(t *testing.T) {
	hash := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	events := []core.Event{
		core.EffectPlanned{ID: "e-00000000000000a1", Type: core.WorldEffectRequest, Path: "/w/workspace/requests/e-00000000000000a1.json", ContentHash: "h1", TaskHash: hash},
		core.EffectPlanned{ID: "e-00000000000000a2", Type: core.WorldEffectRequest, Path: "/w/workspace/requests/e-00000000000000a2.json", ContentHash: "h2", TaskHash: hash},
	}
	check := func(path, contentHash string) (bool, bool) {
		return path == "/w/workspace/requests/e-00000000000000a1.json" && contentHash == "h1", false
	}
	rec := boot.RecoverOrphansEx(events, check, nil)
	seen := map[string]core.EffectDone{}
	for _, e := range rec.Events {
		d := e.(core.EffectDone)
		seen[d.ID] = d
	}
	if d := seen["e-00000000000000a1"]; !d.OK || d.Type != core.WorldEffectRequest || d.TaskHash != hash {
		t.Fatalf("recovered world request lost TaskHash: %+v", d)
	}
	if d := seen["e-00000000000000a2"]; d.OK || d.Type != core.WorldEffectRequest || d.TaskHash != hash {
		t.Fatalf("orphaned world request lost TaskHash: %+v", d)
	}
}
