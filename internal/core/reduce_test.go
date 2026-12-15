package core_test

import (
	"reflect"
	"testing"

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
