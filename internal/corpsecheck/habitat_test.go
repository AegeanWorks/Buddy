package corpsecheck_test

import (
	"testing"

	"buddy/internal/core"
	"buddy/internal/corpsecheck"
	"buddy/internal/habitat"
	"buddy/internal/shell/store"
)

func TestFromLogIgnoresHabitatActions(t *testing.T) {
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Tick", Event: core.Tick{Ts: 0}},
		{Seq: 2, Kind: "HabitatAction", Event: core.HabitatAction{Action: habitat.ActionMove}},
		{Seq: 3, Kind: "Tick", Event: core.Tick{Ts: 400_000}},
	}
	samples, dur := corpsecheck.FromLog(recs)
	if dur != 400 {
		t.Fatalf("duration = %.0fs, want 400s", dur)
	}
	for _, s := range samples {
		if s.Action != core.ActionIdle {
			t.Fatalf("habitat action leaked into liveness samples: %+v", samples)
		}
	}
}
