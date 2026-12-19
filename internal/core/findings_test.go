package core_test

import (
	"math"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestStageCommitmentResolutionReturnsExploring(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Committed{Action: core.ActionNoticed, Target: "h1", DeadlineS: 10},
	})
	if st.Stage != core.StageAwakeAttending {
		t.Fatalf("committed stage = %q, want %q", st.Stage, core.StageAwakeAttending)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.CommitmentKept{Action: core.ActionNoticed, Target: "h1"},
	})
	if st.Stage != core.StageAwakeExploring {
		t.Fatalf("kept commitment stage = %q, want %q", st.Stage, core.StageAwakeExploring)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.Committed{Action: core.ActionNoticed, Target: "h2", DeadlineS: 10},
	})
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.CommitmentBroken{Action: core.ActionNoticed, Target: "h2", Reason: "deadline"},
	})
	if st.Stage != core.StageAwakeExploring {
		t.Fatalf("broken commitment stage = %q, want %q", st.Stage, core.StageAwakeExploring)
	}
}

func TestEmptyEffectIDCompletionsAreNotDeduplicated(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.EffectDone{ID: "", OK: true, Hash: "a"},
		core.EffectDone{ID: "", OK: true, Hash: "b"},
	})
	if st.JournalCount != 2 {
		t.Fatalf("two ID-less completions should both apply, journals=%d", st.JournalCount)
	}
	if len(st.AppliedOrder) != 0 {
		t.Fatalf("empty IDs must not enter AppliedOrder: %+v", st.AppliedOrder)
	}
}

func TestPredictionNotArmedWhileAsyncEffectInFlight(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.ActiveEffectID = "e-00000000000000aa"
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(500e6)}})
	if st.PredPending {
		t.Fatal("prediction must not be armed while an async effect blocks deliberation")
	}
}

func TestSleepPreservesIdleWindowForLivenessCalibration(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Energy.Deficit = 0.99 // next awake tick sleeps
	st.IdleTicks = 5
	st.IdleSeconds = 100
	st.IdleWindowS = 150
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(60 * 1e9)}})
	if st.Mode != core.ModeAsleep {
		t.Fatalf("expected asleep, got mode=%v", st.Mode)
	}
	// Quiet time pauses while asleep but the episode window is retained; liveness
	// calibration/goldens depend on this behavior.
	if st.IdleTicks != 5 || st.IdleSeconds != 100 || st.IdleWindowS != 150 {
		t.Fatalf("sleep changed idle episode: ticks=%d seconds=%.1f window=%.1f",
			st.IdleTicks, st.IdleSeconds, st.IdleWindowS)
	}
}

func TestHaltBreaksCommitmentAndClearsPending(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "h1"
	st.CommitmentDeadlineS = 100
	st.PendingNotice = "h1"
	st.PendingFrom = "peer-a"
	st, em, _ := core.Reduce(cfg, st, []core.Event{core.Halted{Reason: core.HaltVeto}})
	if st.PendingNotice != "" || st.PendingFrom != "" {
		t.Fatalf("halt must clear pending notice/from: %q/%q", st.PendingNotice, st.PendingFrom)
	}
	if !hasEvent[core.CommitmentBroken](em, func(b core.CommitmentBroken) bool {
		return b.Action == core.ActionNoticed && b.Target == "h1" && b.Reason == "halt"
	}) {
		t.Fatalf("halt should emit CommitmentBroken, emitted=%v", em)
	}
	st, _, _ = core.Reduce(cfg, st, em)
	if st.CommitmentActive || st.CommitmentsBroken != 1 {
		t.Fatalf("halt did not resolve commitment: active=%v broken=%d", st.CommitmentActive, st.CommitmentsBroken)
	}
}

func TestParamTunedRejectsNonFinite(t *testing.T) {
	cfg := config.Default()
	base := core.NewState()
	base.NoticeThr = 0.4
	base.ThrLearned = true
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		st, _, _ := core.Reduce(cfg, base, []core.Event{
			core.ParamTuned{Param: "notice_thr", To: v},
		})
		if st.ThrLearned != base.ThrLearned || st.NoticeThr != base.NoticeThr {
			t.Fatalf("non-finite To %v changed state: learned=%v thr=%v", v, st.ThrLearned, st.NoticeThr)
		}
	}
}

func TestNewCommitmentBreaksSupersededSlot(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionSelf
	st.CommitmentTarget = "self"
	st.CommitmentDeadlineS = 100
	st.IdleWindowS = 1
	st.IdleSeconds = 2
	_, em, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(500e6)}})
	if !hasEvent[core.CommitmentBroken](em, func(b core.CommitmentBroken) bool {
		return b.Reason == "superseded" && b.Action == core.ActionSelf
	}) {
		t.Fatalf("superseding commitment should emit CommitmentBroken(superseded), emitted=%v", em)
	}
}
