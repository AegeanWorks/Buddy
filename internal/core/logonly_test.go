package core_test

import (
	"reflect"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestLogOnlyEventsFoldAsStateNoOps(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	for _, ev := range []core.Event{
		core.EffectRequested{ID: "e-0000000000000b01", Type: "write-journal", KindName: "self"},
		core.PredictionChecked{Matched: true, Predicted: core.ActionNoticed, Actual: core.ActionNoticed, Reason: "action"},
	} {
		out, emitted, reqs := core.Reduce(cfg, st, []core.Event{ev})
		if !reflect.DeepEqual(out, st) {
			t.Fatalf("%s changed state: %+v -> %+v", ev.Kind(), st, out)
		}
		if len(emitted) != 0 || len(reqs) != 0 {
			t.Fatalf("%s emitted events/effects: emitted=%v reqs=%v", ev.Kind(), emitted, reqs)
		}
	}
}
