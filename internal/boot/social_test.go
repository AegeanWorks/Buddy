package boot_test

import (
	"testing"

	"buddy/internal/boot"
	"buddy/internal/core"
)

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
