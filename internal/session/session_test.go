package session_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
)

// Preview must not mutate the session; Commit applies the staged state.
func TestPreviewDoesNotMutateAndCommitApplies(t *testing.T) {
	cfg := config.Default()
	sess := session.New(cfg, core.NewState())
	before := sess.St.TickCount

	next, _, _ := sess.Preview([]core.Event{core.Tick{Ts: 1000, Dt: int64(500e6)}})
	if sess.St.TickCount != before {
		t.Fatalf("Preview mutated the session: tickcount %d -> %d", before, sess.St.TickCount)
	}
	if next.TickCount != before+1 {
		t.Fatalf("staged state should advance the tick: got %d", next.TickCount)
	}
	sess.Commit(next)
	if sess.St.TickCount != before+1 {
		t.Fatalf("Commit did not apply the staged state")
	}
}

// Preview must fold reducer-emitted events into the staged state (the same second
// fold Commit applies), not only the input events.
func TestPreviewFoldsEmittedEvents(t *testing.T) {
	cfg := config.Default()
	sess := session.New(cfg, core.NewState())
	// A huge dt triggers a ClockJump emitted event (dt capped -> emitted record).
	next, emitted, _ := sess.Preview([]core.Event{core.Tick{Ts: 1000, Dt: int64(48 * 3600 * 1e9)}})
	found := false
	for _, e := range emitted {
		if _, ok := e.(core.ClockJump); ok {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a ClockJump emitted event, got %v", emitted)
	}
	// The staged state must already include the emitted event's fold (ClockJumpCount).
	if next.ClockJumpCount == 0 {
		t.Fatalf("staged state did not fold the emitted ClockJump event: count=%d", next.ClockJumpCount)
	}
	if sess.St.ClockJumpCount != 0 {
		t.Fatalf("Preview mutated the session: ClockJumpCount=%d", sess.St.ClockJumpCount)
	}
	sess.Commit(next)
	if sess.St.ClockJumpCount != 1 {
		t.Fatalf("Commit state should have ClockJumpCount=1, got %d", sess.St.ClockJumpCount)
	}
}
