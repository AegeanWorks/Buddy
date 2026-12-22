package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestEffectStartedAndDoneLifecycle(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "async"
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.EffectStarted{ID: "e1"}})
	if st.ActiveEffectID != "e1" || st.EffectsStarted != 1 {
		t.Fatalf("EffectStarted not folded: active=%q started=%d", st.ActiveEffectID, st.EffectsStarted)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.EffectDone{ID: "e1", OK: true, Hash: "h"}})
	if st.ActiveEffectID != "" || st.JournalCount != 1 {
		t.Fatalf("EffectDone did not clear active effect: active=%q journals=%d", st.ActiveEffectID, st.JournalCount)
	}
	// Duplicate done remains idempotent and does not resurrect the guard.
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.EffectDone{ID: "e1", OK: true, Hash: "h"}})
	if st.ActiveEffectID != "" || st.JournalCount != 1 {
		t.Fatalf("duplicate EffectDone changed state: active=%q journals=%d", st.ActiveEffectID, st.JournalCount)
	}
}

func TestResumeClearsStaleActiveEffect(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.EffectStarted{ID: "e1"},
		core.Halted{Reason: core.HaltVeto},
	})
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Resume{Cause: core.CauseOperator}})
	if st.Mode != core.ModeAwake || st.ActiveEffectID != "" {
		t.Fatalf("resume left stale in-flight effect: mode=%d active=%q", st.Mode, st.ActiveEffectID)
	}
}

func TestEffectStartedRejectsEmptyDuplicateAndForeign(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.EffectStarted{ID: ""}})
	if st.ActiveEffectID != "" || st.EffectsStarted != 0 {
		t.Fatalf("empty EffectStarted must be ignored: %+v", st)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.EffectStarted{ID: "e1"}})
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.EffectStarted{ID: "e1"}, core.EffectStarted{ID: "e2"}})
	if st.ActiveEffectID != "e1" || st.EffectsStarted != 1 {
		t.Fatalf("duplicate/foreign EffectStarted changed active slot: active=%q started=%d", st.ActiveEffectID, st.EffectsStarted)
	}
}

func TestOutcomeUnknownHaltsAndBreaksCommitment(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "async-unknown"
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.EffectStarted{ID: "e1"},
		core.Committed{Action: core.ActionSelf, Target: "self", DeadlineS: 100},
	})
	st, em, _ := core.Reduce(cfg, st, []core.Event{core.OutcomeUnknown{ID: "e1", Path: "/p", Reason: "outcome-unknown"}})
	if st.Mode != core.ModeHalt || st.ActiveEffectID != "" || st.OutcomesUnknown != 1 {
		t.Fatalf("OutcomeUnknown state: mode=%d active=%q unknown=%d", st.Mode, st.ActiveEffectID, st.OutcomesUnknown)
	}
	if !hasEvent[core.CommitmentBroken](em, func(b core.CommitmentBroken) bool { return b.Reason == "outcome-unknown" }) {
		t.Fatalf("expected CommitmentBroken(outcome-unknown), emitted=%v", em)
	}
	st, _, _ = core.Reduce(cfg, st, em)
	if st.CommitmentActive || st.CommitmentsBroken != 1 {
		t.Fatalf("commitment not broken on unknown outcome: active=%v broken=%d", st.CommitmentActive, st.CommitmentsBroken)
	}
}

// While an async effect is in flight, deliberation is suppressed (no overlapping
// effect request) but the tick/idle clock still advances.
func TestActiveEffectBlocksNewDeliberation(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "async-guard"
	st.PendingNotice = "h"
	st.LastNoticed = "h"
	st.ActiveEffectID = "e1"
	beforeIdle := st.IdleSeconds
	st, em, reqs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(500e6)}})
	if len(reqs) != 0 {
		t.Fatalf("active async effect must block new requests, got %+v", reqs)
	}
	if st.PendingNotice != "h" {
		t.Fatalf("pending notice lost while active effect in flight: %q", st.PendingNotice)
	}
	if st.IdleSeconds <= beforeIdle {
		t.Fatalf("tick/idle clock should still advance while blocked")
	}
	for _, e := range em {
		if _, ok := e.(core.EffectRequested); ok {
			t.Fatalf("no EffectRequested may emit while active: %v", em)
		}
	}
	// Once the effect settles, the pending notice can be deliberated.
	st.ActiveEffectID = ""
	st, _, reqs = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1500, Dt: int64(500e6)}})
	if len(reqs) != 1 || reqs[0].KindName != "noticed" {
		t.Fatalf("expected pending notice request after effect settlement, got %+v", reqs)
	}
}
