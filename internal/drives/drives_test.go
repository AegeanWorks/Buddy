package drives_test

import (
	"math"
	"testing"

	"buddy/internal/drives"
)

func TestStepAwakeClamps(t *testing.T) {
	e, c := drives.StepAwake(0.99, 0.99, 10, 1.0, 1.0, 1)
	if e != 1 || c != 1 {
		t.Fatalf("expected clamp to 1, got %v %v", e, c)
	}
}

func TestStepAwakeMonotone(t *testing.T) {
	e0, c0 := 0.1, 0.1
	e1, c1 := drives.StepAwake(e0, c0, 1, 0.001, 0.001, 1)
	if e1 <= e0 || c1 <= c0 {
		t.Fatalf("deficits should increase while awake: %v->%v %v->%v", e0, e1, c0, c1)
	}
}

func TestRestoreAsleep(t *testing.T) {
	e := drives.RestoreAsleep(1.0, 60, 1.0/60, 1)
	if math.Abs(e) > 1e-9 {
		t.Fatalf("expected restore to 0, got %v", e)
	}
}

func TestStepAwakeUsesDistinctRates(t *testing.T) {
	e, c := drives.StepAwake(0, 0, 1, 1, 0, 1)
	if e != 1 || c != 0 {
		t.Fatalf("energy/curiosity rates crossed: e=%v c=%v, want 1,0", e, c)
	}
}

func TestDecayCuriosityPerMinute(t *testing.T) {
	if got := drives.DecayCuriosity(1, 60, 0.6); math.Abs(got-0.4) > 1e-9 {
		t.Fatalf("DecayCuriosity(1,60,0.6) = %v, want 0.4", got)
	}
}

func TestSatisfyCuriosity(t *testing.T) {
	c := drives.SatisfyCuriosity(0.2, 0.3)
	if c != 0 {
		t.Fatalf("expected clamp 0, got %v", c)
	}
}
