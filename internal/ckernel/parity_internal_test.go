package ckernel

import (
	"math"
	"testing"
)

func parityNear(a, b float64) bool {
	if math.IsNaN(a) || math.IsNaN(b) {
		return math.IsNaN(a) && math.IsNaN(b)
	}
	return math.Abs(a-b) <= 1e-12
}

// Internal parity test: comparisons against ref* cover the active backend
// against the always-compiled Go reference. With cgo this compares C calls to
// Go; with CGO_ENABLED=0 it verifies the pure backend matches that reference.
func TestActiveBackendMatchesPureReference(t *testing.T) {
	t.Logf("ckernel backend = %s", Backend())
	vals := []float64{-2, -1, 0, 0.001, 0.2, 0.5, 0.8, 1, 2, math.NaN(), math.Inf(1), math.Inf(-1)}
	for _, e := range vals {
		for _, c := range vals {
			gotE, gotC := StepAwake(e, c, 10, 0.01, 0.02, 10)
			wantE, wantC := refStepAwake(e, c, 10, 0.01, 0.02, 10)
			if !parityNear(gotE, wantE) || !parityNear(gotC, wantC) {
				t.Fatalf("StepAwake(%v,%v)=(%v,%v), ref (%v,%v)", e, c, gotE, gotC, wantE, wantC)
			}
			if got, want := RestoreAsleep(e, 30, 0.01, 10), refRestoreAsleep(e, 30, 0.01, 10); !parityNear(got, want) {
				t.Fatalf("RestoreAsleep(%v)=%v ref %v", e, got, want)
			}
			if got, want := DecayCuriosity(e, 120, 0.05), refDecayCuriosity(e, 120, 0.05); !parityNear(got, want) {
				t.Fatalf("DecayCuriosity(%v)=%v ref %v", e, got, want)
			}
			if got, want := SatisfyCuriosity(e, 0.3), refSatisfyCuriosity(e, 0.3); !parityNear(got, want) {
				t.Fatalf("SatisfyCuriosity(%v)=%v ref %v", e, got, want)
			}
			if got, want := Clamp01(e), refClamp01(e); !parityNear(got, want) {
				t.Fatalf("Clamp01(%v)=%v ref %v", e, got, want)
			}
		}
	}
	for _, age := range []float64{-1, 0, 1, 3600, 7200, math.Inf(1)} {
		for _, half := range []float64{-60, 0, 3600, 60, math.NaN(), math.Inf(1)} {
			got, want := Seenness(age, half), refSeenness(age, half)
			if !parityNear(got, want) {
				t.Fatalf("Seenness(%v,%v)=%v ref %v", age, half, got, want)
			}
			if got, want := Novelty(got), refNovelty(want); !parityNear(got, want) {
				t.Fatalf("Novelty(%v)=%v ref %v", got, got, want)
			}
		}
	}
	for _, wm := range []float64{0, 0.5, 1, 2, math.NaN()} {
		for _, m := range []float64{-1, 0, 0.5, 1, 1.5} {
			for _, wn := range []float64{0, 0.5, 1} {
				for _, n := range []float64{-1, 0, 0.5, 1, 1.5} {
					if got, want := Salience(wm, m, wn, n), refSalience(wm, m, wn, n); !parityNear(got, want) {
						t.Fatalf("Salience(%v,%v,%v,%v)=%v ref %v", wm, m, wn, n, got, want)
					}
				}
			}
		}
	}
	for _, e := range vals {
		for _, es := range []float64{0, 0.2, 1} {
			for _, c := range vals {
				for _, cs := range []float64{0, 0.2} {
					if got, want := Mismatch(e, es, c, cs), refMismatch(e, es, c, cs); !parityNear(got, want) {
						t.Fatalf("Mismatch(%v,%v,%v,%v)=%v ref %v", e, es, c, cs, got, want)
					}
				}
			}
		}
	}
}
