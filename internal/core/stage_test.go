package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestHierarchicalStageLifecycle(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	if st.Stage != "awake.exploring" || !core.StageValid(st.Stage) {
		t.Fatalf("new state stage = %q, want awake.exploring", st.Stage)
	}
	// Notice commitment moves awake.exploring -> awake.attending; EffectDone
	// returns to awake.exploring.
	st.OrganismID = "stage"
	st.Curiosity.Deficit = 1
	st, em, _ := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "h1", IsNovel: true},
		core.Tick{Ts: 1, Dt: int64(500e6)},
	})
	st, _, _ = core.Reduce(cfg, st, em)
	if st.Stage != "awake.attending" {
		t.Fatalf("after notice commitment stage = %q, want awake.attending", st.Stage)
	}
	st, em, _ = core.Reduce(cfg, st, []core.Event{core.EffectDone{ID: "e1", OK: true, Hash: "h"}})
	st, _, _ = core.Reduce(cfg, st, em)
	if st.Stage != "awake.exploring" {
		t.Fatalf("after EffectDone stage = %q, want awake.exploring", st.Stage)
	}
}

func TestHierarchicalStageSleepDreamWakeHaltDead(t *testing.T) {
	cfg := config.Default()
	cfg.DreamEveryS = 1
	// Enter sleep through mode transition (reconciliation maps awake -> asleep).
	st := core.NewState()
	st.OrganismID = "stage-sleep"
	st.Curiosity.Deficit = 0
	st.Energy.Deficit = 0.95
	st.JournalRefs = []core.Ref{{Hash: "j", Seq: 1}}
	st, em, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: 0}})
	st, _, _ = core.Reduce(cfg, st, em)
	if st.Mode != core.ModeAsleep || st.Stage != "asleep.resting" {
		t.Fatalf("after sleep: mode=%d stage=%q", st.Mode, st.Stage)
	}
	// Dreamed event moves asleep.resting -> asleep.dreaming.
	st, em, _ = core.Reduce(cfg, st, []core.Event{core.Dreamed{Ts: 2, Refs: []core.Ref{{Hash: "j", Seq: 1}}}})
	st, _, _ = core.Reduce(cfg, st, em)
	if st.Stage != "asleep.dreaming" {
		t.Fatalf("after Dreamed stage = %q, want asleep.dreaming", st.Stage)
	}
	// Next Tick (still asleep) returns to asleep.resting.
	st.Energy.Deficit = 0.95
	st, em, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 3, Dt: int64(100e6)}})
	st, _, _ = core.Reduce(cfg, st, em)
	if st.Stage != "asleep.resting" {
		t.Fatalf("after settle tick stage = %q, want asleep.resting", st.Stage)
	}
	// Wake event (or wake transition) returns to awake.exploring.
	st.Energy.Deficit = 0.1
	st, em, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 4, Dt: int64(500e6)}})
	st, _, _ = core.Reduce(cfg, st, em)
	if st.Mode != core.ModeAwake || st.Stage != "awake.exploring" {
		t.Fatalf("after wake: mode=%d stage=%q", st.Mode, st.Stage)
	}
	// Halt/Resume reaches halted.waiting then returns to awake.exploring.
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Halted{Reason: core.HaltVeto}})
	if st.Stage != "halted.waiting" {
		t.Fatalf("after Halted stage = %q", st.Stage)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Resume{Cause: core.CauseOperator}})
	if st.Mode != core.ModeAwake || st.Stage != "awake.exploring" {
		t.Fatalf("after Resume: mode=%d stage=%q", st.Mode, st.Stage)
	}
	// Dead is terminal; Resume cannot revive it.
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Dead{Ts: 5}})
	if st.Stage != "dead" {
		t.Fatalf("after Dead stage = %q", st.Stage)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Resume{Cause: core.CauseOperator}})
	if st.Stage != "dead" || !st.Dead {
		t.Fatalf("Dead must be terminal: stage=%q dead=%v", st.Stage, st.Dead)
	}
}
