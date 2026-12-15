package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

// Idle timing must be cadence-independent: the same real elapsed time reached via
// many fast ticks or few slow ticks must produce the same idle-seconds and the
// same self-journal decision. (Regression: an earlier build assumed 0.5s ticks
// and reported "10 minutes" for 2.4 real seconds at a 2ms interval.)
func TestIdleIsCadenceIndependent(t *testing.T) {
	cfg := config.Default()

	// Case A: 2400 ticks of 1ms = 2.4s elapsed.
	a := core.NewState()
	a.OrganismID = "cad"
	for i := 0; i < 2400; i++ {
		a, _, _ = core.Reduce(cfg, a, []core.Event{core.Tick{Ts: int64(i), Dt: int64(1e6)}})
	}

	// Case B: 24 ticks of 100ms = 2.4s elapsed.
	b := core.NewState()
	b.OrganismID = "cad"
	for i := 0; i < 24; i++ {
		b, _, _ = core.Reduce(cfg, b, []core.Event{core.Tick{Ts: int64(i) * 100, Dt: int64(100e6)}})
	}

	if diff := a.IdleSeconds - b.IdleSeconds; diff > 0.01 || diff < -0.01 {
		t.Fatalf("idle seconds not cadence-independent: fast=%.3f slow=%.3f", a.IdleSeconds, b.IdleSeconds)
	}
	if diff := a.LivedSeconds - b.LivedSeconds; diff > 0.01 || diff < -0.01 {
		t.Fatalf("lived seconds not cadence-independent: fast=%.3f slow=%.3f", a.LivedSeconds, b.LivedSeconds)
	}
	// Neither should have self-journalled yet (window >= 150s).
	if a.PendingNotice != "" || b.PendingNotice != "" {
		t.Fatal("unexpected notice")
	}
}
