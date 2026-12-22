package ckernel_test

import (
	"math"
	"testing"

	"buddy/internal/ckernel"
)

func refClamp01(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func near(a, b float64) bool {
	if math.IsNaN(a) || math.IsNaN(b) {
		return false
	}
	return math.Abs(a-b) <= 1e-12
}

// Differential parity: the C kernel (or pure-Go fallback when CGO_ENABLED=0)
// must match the reference Go formulas across a boundary-heavy grid, including
// NaN/Inf/negative/out-of-range inputs.
func TestKernelMatchesGoReference(t *testing.T) {
	t.Logf("ckernel backend = %s", ckernel.Backend())
	vals := []float64{-2, -1, 0, 0.001, 0.2, 0.5, 0.8, 1, 2, math.NaN(), math.Inf(1), math.Inf(-1)}
	for _, e := range vals {
		for _, c := range vals {
			gotE, gotC := ckernel.StepAwake(e, c, 10, 0.01, 0.02, 10)
			wantE := refClamp01(e + 0.01*10*10)
			wantC := refClamp01(c + 0.02*10*10)
			if !near(gotE, wantE) || !near(gotC, wantC) {
				t.Fatalf("StepAwake(%v,%v)=(%v,%v), want (%v,%v)", e, c, gotE, gotC, wantE, wantC)
			}
			gotR := ckernel.RestoreAsleep(e, 30, 0.01, 10)
			if want := refClamp01(e - 0.01*30*10); !near(gotR, want) {
				t.Fatalf("RestoreAsleep(%v)=%v want %v", e, gotR, want)
			}
			gotD := ckernel.DecayCuriosity(e, 120, 0.05)
			if want := refClamp01(e - 0.05*(120/60.0)); !near(gotD, want) {
				t.Fatalf("DecayCuriosity(%v)=%v want %v", e, gotD, want)
			}
			gotS := ckernel.SatisfyCuriosity(e, 0.3)
			if want := refClamp01(e - 0.3); !near(gotS, want) {
				t.Fatalf("SatisfyCuriosity(%v)=%v want %v", e, gotS, want)
			}
		}
	}
	for _, wm := range []float64{0, 0.5, 1, 2, math.NaN()} {
		for _, m := range []float64{-1, 0, 0.5, 1, 1.5} {
			for _, wn := range []float64{0, 0.5, 1} {
				for _, n := range []float64{-1, 0, 0.5, 1, 1.5} {
					got := ckernel.Salience(wm, m, wn, n)
					want := refClamp01(wm*m + wn*n)
					if !near(got, want) {
						t.Fatalf("Salience(%v,%v,%v,%v)=%v want %v", wm, m, wn, n, got, want)
					}
				}
			}
		}
	}
	for _, e := range vals {
		for _, es := range []float64{0, 0.2, 1} {
			for _, c := range vals {
				for _, cs := range []float64{0, 0.2} {
					got := ckernel.Mismatch(e, es, c, cs)
					m := (math.Abs(e-es) + math.Abs(c-cs)) / 2.0
					if want := refClamp01(m); !near(got, want) {
						t.Fatalf("Mismatch(%v,%v,%v,%v)=%v want %v", e, es, c, cs, got, want)
					}
				}
			}
		}
	}
	for _, age := range []float64{-1, 0, 1, 3600, 7200, math.Inf(1), math.NaN()} {
		for _, half := range []float64{-60, 0, 3600, 60, math.NaN(), math.Inf(1)} {
			got := ckernel.Seenness(age, half)
			var want float64
			switch {
			case math.IsNaN(age) || age <= 0:
				want = 1
			case math.IsNaN(half) || half <= 0:
				want = 0
			default:
				want = math.Exp(-age / half)
				if math.IsNaN(want) {
					want = 0
				}
			}
			if !near(got, want) {
				t.Fatalf("Seenness(%v,%v)=%v want %v", age, half, got, want)
			}
			if !near(ckernel.Novelty(got), refClamp01(1-got)) {
				t.Fatalf("Novelty(%v) mismatch", got)
			}
		}
	}
	// Sign/scale edge cases through the full kernel surface must match the Go
	// reference too (negative dt/rates/amounts clamp to the same boundaries).
	for _, v := range []float64{-math.Inf(1), -1, -0.5, 0, 0.5, 1, 2, math.Inf(1)} {
		if !near(ckernel.Clamp01(v), refClamp01(v)) {
			t.Fatalf("Clamp01(%v)=%v", v, ckernel.Clamp01(v))
		}
	}
	if e, c := ckernel.StepAwake(0.4, 0.4, -10, 1, 1, 10); !near(e, 0) || !near(c, 0) {
		t.Fatalf("negative dt should clamp to 0, got %v %v", e, c)
	}
	if got := ckernel.SatisfyCuriosity(0.4, -0.3); !near(got, 0.7) {
		t.Fatalf("negative satisfy amount = %v", got)
	}
	if got := ckernel.Clamp01(math.NaN()); got != 0 {
		t.Fatalf("Clamp01(NaN)=%v want 0", got)
	}
}
