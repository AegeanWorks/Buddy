package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

// Notice commitment: selecting a notice opens the slot with an awake-clock
// deadline; folding the completed journal resolves it as kept.
func TestCommitmentNoticeKeptAndSurvivesSleep(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "commit-1"
	st.Curiosity.Deficit = 1.0

	st, em, reqs := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "h1", IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500e6)},
	})
	if len(reqs) != 1 || reqs[0].KindName != "noticed" {
		t.Fatalf("expected a noticed effect request, got %+v", reqs)
	}
	var committed *core.Committed
	for _, e := range em {
		if c, ok := e.(core.Committed); ok {
			committed = &c
		}
	}
	if committed == nil || committed.Action != core.ActionNoticed || committed.Target != "h1" {
		t.Fatalf("expected Committed(noticed,h1), emitted=%v", em)
	}
	st, _, _ = core.Reduce(cfg, st, em)
	if !st.CommitmentActive || st.CommitmentAction != core.ActionNoticed || st.CommitmentTarget != "h1" {
		t.Fatalf("commitment slot not open: %+v", st)
	}
	wantDeadline := st.AwakeSeconds + 2*float64(cfg.IdleAfterMaxS)
	if st.CommitmentDeadlineS != wantDeadline {
		t.Fatalf("deadline = %.1f, want %.1f", st.CommitmentDeadlineS, wantDeadline)
	}

	// Sleep does not consume the awake-clock deadline: a tick while Asleep must
	// leave the commitment open with the same deadline (and waking preserves it).
	st.Mode = core.ModeAsleep
	st.Energy.Deficit = 0.1
	deadline := st.CommitmentDeadlineS
	st, em2, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 2000, Dt: int64(500e6)}})
	for _, e := range em2 {
		if _, broken := e.(core.CommitmentBroken); broken {
			t.Fatalf("sleep tick must not break the commitment: %v", em2)
		}
	}
	st, _, _ = core.Reduce(cfg, st, em2)
	if !st.CommitmentActive || st.CommitmentDeadlineS != deadline {
		t.Fatalf("commitment lost/deadline moved over sleep: active=%v deadline=%.1f want=%.1f",
			st.CommitmentActive, st.CommitmentDeadlineS, deadline)
	}

	done := core.EffectDone{ID: reqs[0].ID, OK: true, Path: "p", Hash: "jh1"}
	st, em3, _ := core.Reduce(cfg, st, []core.Event{done})
	if !hasEvent[core.CommitmentKept](em3, func(k core.CommitmentKept) bool {
		return k.Action == core.ActionNoticed && k.Target == "h1"
	}) {
		t.Fatalf("expected CommitmentKept emitted, got %v", em3)
	}
	st, _, _ = core.Reduce(cfg, st, em3)
	if st.CommitmentActive || st.CommitmentsKept != 1 || st.CommitmentsBroken != 0 {
		t.Fatalf("commitment not resolved kept: active=%v kept=%d broken=%d",
			st.CommitmentActive, st.CommitmentsKept, st.CommitmentsBroken)
	}
}

// An active notice commitment that outlives its awake-seconds deadline breaks
// visibly and abandons the pending notice.
func TestCommitmentDeadlineBreaksPendingNotice(t *testing.T) {
	cfg := config.Default()
	cfg.IdleAfterMaxS = 10 // 20s awake deadline
	st := core.NewState()
	st.OrganismID = "commit-deadline"
	st.Curiosity.Deficit = 0.0
	st.Energy.Deficit = 0.1
	st.AwakeSeconds = 10
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "stuck"
	st.CommitmentDeadlineS = 5
	st.PendingNotice = "stuck"
	st.LastNoticed = "stuck"

	st, em, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
	if st.PendingNotice != "" {
		t.Fatalf("broken notice commitment should clear PendingNotice, got %q", st.PendingNotice)
	}
	if !hasEvent[core.CommitmentBroken](em, func(b core.CommitmentBroken) bool {
		return b.Action == core.ActionNoticed && b.Target == "stuck" && b.Reason == "deadline"
	}) {
		t.Fatalf("expected CommitmentBroken(deadline), emitted=%v", em)
	}
	st, _, _ = core.Reduce(cfg, st, em)
	if st.CommitmentActive || st.CommitmentsBroken != 1 || st.CommitmentsKept != 0 {
		t.Fatalf("broken commitment not resolved: active=%v kept=%d broken=%d",
			st.CommitmentActive, st.CommitmentsKept, st.CommitmentsBroken)
	}
}

// Self-journal commitment: opened when idle self-initiation requests the effect,
// kept on OK EffectDone, broken when the effect fails.
func TestCommitmentSelfKeptAndFailedBroken(t *testing.T) {
	cfg := config.Default()
	mk := func() (core.State, []core.Event, []core.EffectRequested) {
		st := core.NewState()
		st.OrganismID = "commit-self"
		st.Curiosity.Deficit = 0
		st.Energy.Deficit = 0.1
		st.IdleWindowS = 1
		st.IdleSeconds = 2
		s, em, reqs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: 0}})
		if len(reqs) != 1 || reqs[0].KindName != "self" {
			t.Fatalf("expected self request, got %+v", reqs)
		}
		return s, em, reqs
	}

	st, em, reqs := mk()
	if !hasEvent[core.Committed](em, func(c core.Committed) bool {
		return c.Action == core.ActionSelf && c.Target == "self"
	}) {
		t.Fatalf("expected Committed(self), emitted=%v", em)
	}
	st, _, _ = core.Reduce(cfg, st, em)
	if !st.CommitmentActive || st.CommitmentAction != core.ActionSelf {
		t.Fatalf("self commitment not open: %+v", st)
	}
	okDone := core.EffectDone{ID: reqs[0].ID, OK: true, Hash: "jh"}
	st, em, _ = core.Reduce(cfg, st, []core.Event{okDone})
	if !hasEvent[core.CommitmentKept](em, func(k core.CommitmentKept) bool { return k.Action == core.ActionSelf }) {
		t.Fatalf("expected CommitmentKept(self), emitted=%v", em)
	}
	st, _, _ = core.Reduce(cfg, st, em)
	if st.CommitmentActive || st.CommitmentsKept != 1 {
		t.Fatalf("self commitment should be kept: active=%v kept=%d", st.CommitmentActive, st.CommitmentsKept)
	}

	// Failure path: broken + halt.
	st2, em2, reqs2 := mk()
	st2, _, _ = core.Reduce(cfg, st2, em2)
	failDone := core.EffectDone{ID: reqs2[0].ID, OK: false, Reason: "disk"}
	st2, em3, _ := core.Reduce(cfg, st2, []core.Event{failDone, core.Halted{Reason: core.HaltAppend}})
	if !hasEvent[core.CommitmentBroken](em3, func(b core.CommitmentBroken) bool {
		return b.Action == core.ActionSelf && b.Reason == "effect-failed"
	}) {
		t.Fatalf("expected CommitmentBroken(effect-failed), emitted=%v", em3)
	}
	st2, _, _ = core.Reduce(cfg, st2, em3)
	if st2.CommitmentActive || st2.CommitmentsBroken != 1 || st2.Mode != core.ModeHalt {
		t.Fatalf("failed commitment state: active=%v broken=%d mode=%d",
			st2.CommitmentActive, st2.CommitmentsBroken, st2.Mode)
	}
}

func hasEvent[T any](evs []core.Event, pred func(T) bool) bool {
	for _, e := range evs {
		if v, ok := e.(T); ok && pred(v) {
			return true
		}
	}
	return false
}
