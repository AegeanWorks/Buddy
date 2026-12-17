package core_test

import (
	"reflect"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

func reduceAll(cfg config.Config, st core.State, evs []core.Event) core.State {
	s, _, _ := core.Reduce(cfg, st, evs)
	return s
}

func TestReplayEqualityIncremental(t *testing.T) {
	cfg := config.Default()
	evs := []core.Event{
		core.Genesis{OrganismID: "buddy-1", SoftIdentity: "curious"},
		core.Tick{Ts: 1, Dt: int64(1e9)},
		core.Perceived{Source: "inbox", Hash: "h1", Size: 10, IsNovel: true},
		core.EffectDone{ID: "e1", OK: true, Hash: "jh1"},
		core.Tick{Ts: 2, Dt: int64(1e9)},
		core.Halted{Reason: core.HaltVeto},
		core.Resume{Cause: core.CauseOperator},
	}
	all, _, _ := core.Reduce(cfg, core.NewState(), evs)

	st := core.NewState()
	i := 0
	for i < len(evs) {
		st, _, _ = core.Reduce(cfg, st, evs[i:i+1])
		i++
	}
	if !reflect.DeepEqual(all, st) {
		t.Fatalf("incremental reduce != batch reduce\nbatch=%+v\nincr=%+v", all, st)
	}
}

func TestReducerDelta(t *testing.T) {
	cfg := config.Default()
	bigTick := core.Tick{Ts: 1, Dt: 1000 * int64(1e9)}
	cases := []struct {
		name string
		pre  []core.Event
		ev   core.Event
	}{
		{"Genesis", nil, core.Genesis{OrganismID: "b1", SoftIdentity: "s"}},
		{"Tick", nil, core.Tick{Ts: 1, Dt: int64(1e9)}},
		{"Perceived", nil, core.Perceived{Hash: "h1", IsNovel: true}},
		{"EffectDone", nil, core.EffectDone{ID: "e1", OK: true, Hash: "jh1"}},
		{"NovelIgnored", nil, core.NovelIgnored{Hash: "h", Salience: 0.1}},
		{"EffectPlanned", nil, core.EffectPlanned{ID: "e", ContentHash: "c"}},
		{"Halted", nil, core.Halted{Reason: core.HaltVeto}},
		{"Briefing", nil, core.Briefing{OrganismID: "b1"}},
		{"ResumeNote", nil, core.ResumeNote{Ts: 1}},
		{"Dead", nil, core.Dead{Ts: 1}},
		{"ClockJump", nil, core.ClockJump{Dt: 1}},
		{"Wake", []core.Event{bigTick}, core.Wake{Cause: core.CauseScheduled}},
		{"Slept", nil, core.Slept{Energy: 0.9}},
		{"ParamTuned", nil, core.ParamTuned{Param: "notice_thr", From: 0.5, To: 0.55, Reason: "tempo-high"}},
		{"LogTruncated", nil, core.LogTruncated{BytesRemoved: 12, ResumedAtSeq: 5}},
		{"BudgetTrip", nil, core.BudgetTrip{WorkMs: 900, BudgetMs: 500}},
		{"Degraded", nil, core.Degraded{Level: 1, Reason: "over-budget"}},
		{"Recovered", nil, core.Recovered{Level: 0}},
		{"Resume", []core.Event{core.Halted{}}, core.Resume{Cause: core.CauseOperator}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pre := reduceAll(cfg, core.NewState(), c.pre)
			with := reduceAll(cfg, pre, []core.Event{c.ev})
			if reflect.DeepEqual(pre, with) {
				t.Fatalf("event %s did not change state (reducer-delta violated)", c.name)
			}
		})
	}
}

func TestTickCanSleepAndWake(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: 1000 * int64(1e9)}})
	if st.Mode != core.ModeAsleep {
		t.Fatalf("expected asleep after huge energy accrual, got %v", st.Mode)
	}
	for i := 0; i < 1000 && st.Mode == core.ModeAsleep; i++ {
		st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 2, Dt: 500 * int64(1e6)}})
	}
	if st.Mode != core.ModeAwake {
		t.Fatalf("expected to wake after restore, got %v", st.Mode)
	}
}

// Fold order is monotone: Degraded only raises the rung, Recovered only lowers
// it, and a Degraded level 4 halts. Out-of-order/duplicate records cannot corrupt
// the ladder or diverge from the live runner.
func TestDegradationFoldMonotone(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Degraded{Level: 2, Reason: "a"},
		core.Degraded{Level: 1, Reason: "dup"},
	})
	if st.DegLevel != 2 {
		t.Fatalf("lower Degraded regressed rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Recovered{Level: 3}})
	if st.DegLevel != 2 {
		t.Fatalf("Recovered raised rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Recovered{Level: 1}})
	if st.DegLevel != 1 {
		t.Fatalf("Recovered did not lower rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, core.NewState(), []core.Event{core.Recovered{Level: 3}})
	if st.DegLevel != 0 {
		t.Fatalf("stray Recovered raised healthy rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, core.NewState(), []core.Event{core.Degraded{Level: 4, Reason: "halt"}})
	if st.DegLevel != 4 || st.Mode != core.ModeHalt {
		t.Fatalf("Degraded 4 must halt: level=%d mode=%d", st.DegLevel, st.Mode)
	}
}

// A zero-value State (nil Seen map) must not panic on a novel Perceived event.
func TestZeroStateNovelPerceivedDoesNotPanic(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.State{}, []core.Event{core.Perceived{Source: "inbox", Hash: "h", Size: 1, IsNovel: true}})
	if st.Seen == nil {
		t.Fatal("Seen map not lazily initialized")
	}
}

// Operator Resume lowers the degradation rung so a rung-4 halt cannot be bypassed.
func TestResumeLowersDegradeLevel(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Degraded{Level: 4, Reason: "halt"},
	})
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Resume{Cause: core.CauseOperator}})
	if st.Mode != core.ModeAwake || st.DegLevel != 0 {
		t.Fatalf("resume must wake and clear rung: mode=%d level=%d", st.Mode, st.DegLevel)
	}
}

// Level 3 disables self-tuning: meaningful actions must not accumulate in the
// tuning window while the rung is >= 3.
func TestDegradationLevel3SuppressesTuningAccumulation(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Degraded{Level: 3, Reason: "test"}})
	st.PendingNotice = "novel"
	before := st.TuneActions
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	if st.TuneActions != before {
		t.Fatalf("level 3 must not accumulate TuneActions: %d -> %d", before, st.TuneActions)
	}
}

// The failed-effect halt rule: an orphaned (never ran) failure does not halt; a
// live failure halts and clears any pending forecast.
func TestFailedEffectHaltRule(t *testing.T) {
	cfg := config.Default()
	// An orphaned EffectDone is terminal as well: a torn Halted tail must not
	// leave an organism awake after a missing artifact.
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.EffectDone{ID: "e", OK: false, Reason: core.EffectReasonOrphaned},
	})
	if st.Mode != core.ModeHalt {
		t.Fatal("orphaned EffectDone must halt on replay (torn Halted defense)")
	}
	st.PredPending = true
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.EffectDone{ID: "e2", OK: false, Reason: "disk"},
	})
	if st.Mode != core.ModeHalt || st.PredPending {
		t.Fatalf("live failure must halt and clear pending forecast: mode=%d pending=%v", st.Mode, st.PredPending)
	}
}
