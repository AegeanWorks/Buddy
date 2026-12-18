package corpsecheck

import (
	"math"
	"testing"
)

func TestIntervalCVSkipsNonPositiveGaps(t *testing.T) {
	// Two positive gaps 10 and 30: mean 20, population std 10, CV 0.5.
	if got := intervalCV([]int64{0, 10, 40}); math.Abs(got-0.5) > 1e-9 {
		t.Fatalf("intervalCV([0,10,40]) = %v, want 0.5", got)
	}
	// Duplicate and backward timestamps are skipped, leaving 10 and 30.
	if got := intervalCV([]int64{0, 10, 10, 40, 20}); math.Abs(got-0.5) > 1e-9 {
		t.Fatalf("intervalCV with duplicate/backward timestamps = %v, want 0.5", got)
	}
	// Fewer than two positive gaps: no interval CV (check does not fire).
	if got := intervalCV([]int64{100, 100, 100}); got != 0 {
		t.Fatalf("intervalCV of equal timestamps = %v, want 0", got)
	}
}
