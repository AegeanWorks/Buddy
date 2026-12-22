package corpsecheck

import (
	"math"
	"testing"

	"buddy/internal/core"
)

func TestIntervalCVSkipsNonPositiveAndSleepSpans(t *testing.T) {
	awake := func(ts int64) Sample { return Sample{Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: ts} }
	sleep := func(ts int64) Sample { return Sample{Action: core.ActionSleep, Mode: core.ModeAsleep, TsMs: ts} }
	// Two positive gaps 10 and 30: mean 20, population std 10, CV 0.5.
	if got, ok := intervalCV([]Sample{awake(0), awake(10), awake(40)}); !ok || math.Abs(got-0.5) > 1e-9 {
		t.Fatalf("intervalCV([0,10,40]) = %v,%v, want 0.5,true", got, ok)
	}
	// Duplicate and backward timestamps are skipped, leaving 10 and 30.
	if got, ok := intervalCV([]Sample{awake(0), awake(10), awake(10), awake(40), awake(20)}); !ok || math.Abs(got-0.5) > 1e-9 {
		t.Fatalf("intervalCV with duplicate/backward timestamps = %v,%v, want 0.5,true", got, ok)
	}
	// A sleep span after a sleep sample is excluded; the gap into sleep counts.
	if got, ok := intervalCV([]Sample{awake(0), awake(10), sleep(20), awake(1000), awake(1010), sleep(1020)}); !ok || got != 0 {
		t.Fatalf("intervalCV with sleep span = %v,%v, want 0,true", got, ok)
	}
	// Fewer than two positive gaps: no interval CV evidence (check does not fire).
	if got, ok := intervalCV([]Sample{awake(100), awake(100), awake(100)}); ok || got != 0 {
		t.Fatalf("intervalCV of equal timestamps = %v,%v, want 0,false", got, ok)
	}
}
