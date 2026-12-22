package core_test

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
)

func habitatConfig() config.Config {
	cfg := config.Default()
	cfg.HabitatEnabled = true
	return cfg
}

func TestHabitatDisabledLeavesNoStateOrEvents(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "nod", SoftIdentity: "curious"}})
	if st.Habitat != nil {
		t.Fatalf("disabled habitat created state: %+v", st.Habitat)
	}
	for i := 0; i < 200; i++ {
		_, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i) * 500, Dt: int64(500 * time.Millisecond)}})
		for _, ev := range emitted {
			if _, ok := ev.(core.HabitatAction); ok {
				t.Fatalf("disabled habitat emitted %T", ev)
			}
		}
	}
}

func TestHabitatActionReducerDeltaAndNoOps(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "hab", SoftIdentity: "curious"}})
	if st.Habitat == nil || !habitat.Valid(*st.Habitat) {
		t.Fatalf("genesis did not initialize valid habitat: %+v", st.Habitat)
	}
	original := st.Clone()

	moved, _, _ := core.Reduce(cfg, st, []core.Event{core.HabitatAction{Action: habitat.ActionMove}})
	if reflect.DeepEqual(moved, st) {
		t.Fatal("valid Move did not change state (reducer-delta violated)")
	}
	if moved.Habitat.Place != habitat.PlaceGrove || moved.Habitat.Moves != 1 {
		t.Fatalf("move transition wrong: %+v", moved.Habitat)
	}
	if !reflect.DeepEqual(st, original) {
		t.Fatal("folding habitat action mutated the input state")
	}

	foraged, _, _ := core.Reduce(cfg, moved, []core.Event{core.HabitatAction{Action: habitat.ActionForage}})
	if foraged.Habitat.GroveYield != habitat.GroveCap-1 || foraged.Habitat.Carrying != 1 || foraged.Habitat.Forages != 1 {
		t.Fatalf("forage transition wrong: %+v", foraged.Habitat)
	}
	full, _, _ := core.Reduce(cfg, foraged, []core.Event{core.HabitatAction{Action: habitat.ActionForage}})
	if !reflect.DeepEqual(full, foraged) {
		t.Fatalf("forage at carrying cap must be a no-op: %+v -> %+v", foraged.Habitat, full.Habitat)
	}
	back, _, _ := core.Reduce(cfg, full, []core.Event{core.HabitatAction{Action: habitat.ActionMove}})
	ate, _, _ := core.Reduce(cfg, back, []core.Event{core.HabitatAction{Action: habitat.ActionEat}})
	if ate.Habitat.Eats != 1 || ate.Habitat.Carrying != 0 || ate.Habitat.Hunger >= habitat.HungerThreshold || !habitat.Valid(*ate.Habitat) {
		t.Fatalf("eat transition wrong: %+v", ate.Habitat)
	}
	asleep, _, _ := core.Reduce(cfg, moved, []core.Event{core.Slept{Energy: 0.9}})
	halted, _, _ := core.Reduce(cfg, moved, []core.Event{core.Halted{Reason: core.HaltVeto}})
	dead, _, _ := core.Reduce(cfg, moved, []core.Event{core.Dead{Ts: 1, Reason: core.HaltSignal}})
	corrupt := moved.Clone()
	corrupt.Habitat.Hunger = math.NaN()

	invalid := []struct {
		name string
		cfg  config.Config
		pre  core.State
		ev   core.Event
	}{
		{"forage at den", cfg, st, core.HabitatAction{Action: habitat.ActionForage}},
		{"eat empty", cfg, st, core.HabitatAction{Action: habitat.ActionEat}},
		{"unknown action", cfg, moved, core.HabitatAction{Action: habitat.Action(99)}},
		{"disabled config", config.Default(), st, core.HabitatAction{Action: habitat.ActionMove}},
		{"nil habitat", cfg, core.NewState(), core.HabitatAction{Action: habitat.ActionMove}},
		{"asleep", cfg, asleep, core.HabitatAction{Action: habitat.ActionForage}},
		{"halted", cfg, halted, core.HabitatAction{Action: habitat.ActionMove}},
		{"dead", cfg, dead, core.HabitatAction{Action: habitat.ActionMove}},
		{"corrupt habitat", cfg, corrupt, core.HabitatAction{Action: habitat.ActionMove}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			got, _, _ := core.Reduce(tc.cfg, tc.pre, []core.Event{tc.ev})
			if !reflect.DeepEqual(got, tc.pre) {
				t.Fatalf("invalid habitat event changed state: %+v -> %+v", tc.pre.Habitat, got.Habitat)
			}
		})
	}
}

func TestHabitatBatchPreservesStateAcrossClone(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "hab-batch", SoftIdentity: "curious"}})
	got, _, _ := core.Reduce(cfg, st, []core.Event{
		core.HabitatAction{Action: habitat.ActionMove},
		core.GoalSet{ID: "g1", Text: "keep moving", Provenance: "operator", Mutability: core.GoalMutabilityFixed, Ts: 10},
	})
	if got.Habitat == nil || got.Habitat.Moves != 1 || got.Habitat.Place != habitat.PlaceGrove {
		t.Fatalf("clone after habitat action lost the fold: %+v", got.Habitat)
	}
	if st.Habitat == nil || st.Habitat.Moves != 0 || st.Habitat.Place != habitat.PlaceDen {
		t.Fatalf("batch mutated input habitat: %+v", st.Habitat)
	}

	copied, _, _ := core.Reduce(cfg, st, []core.Event{
		core.GoalSet{ID: "g2", Text: "stay awake", Provenance: "operator", Mutability: core.GoalMutabilityFixed, Ts: 11},
	})
	if copied.Habitat == nil {
		t.Fatal("habitat missing after clone-only batch")
	}
	copied.Habitat.Moves = 99
	if st.Habitat.Moves == 99 {
		t.Fatal("clone-only batch aliased input habitat state")
	}
}

func TestHabitatTickSequenceAndReplay(t *testing.T) {
	cfg := habitatConfig()
	genesis := core.Genesis{OrganismID: "hab-loop", SoftIdentity: "curious"}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{genesis})
	all := []core.Event{genesis}
	var actions []habitat.Action
	for i := 0; i < 280; i++ {
		tick := core.Tick{Ts: int64(i) * 500, Dt: int64(500 * time.Millisecond)}
		all = append(all, tick)
		next, emitted, reqs := core.Reduce(cfg, st, []core.Event{tick})
		if len(reqs) != 0 {
			t.Fatalf("unexpected cognitive effect before 140s: %+v", reqs)
		}
		for _, ev := range emitted {
			all = append(all, ev)
			if ha, ok := ev.(core.HabitatAction); ok {
				actions = append(actions, ha.Action)
			}
		}
		if len(emitted) > 0 {
			next, _, _ = core.Reduce(cfg, next, emitted)
		}
		st = next
		if st.Habitat == nil || !habitat.Valid(*st.Habitat) {
			t.Fatalf("invalid habitat after tick %d: %+v", i, st.Habitat)
		}
	}
	wantFirst := []habitat.Action{habitat.ActionMove, habitat.ActionForage, habitat.ActionMove, habitat.ActionEat}
	if len(actions) < len(wantFirst) || !reflect.DeepEqual(actions[:len(wantFirst)], wantFirst) {
		t.Fatalf("first habitat loop = %v, want %v", actions, wantFirst)
	}
	if st.Habitat.Eats < 3 || st.Habitat.Moves < 6 || st.Habitat.Forages < 3 {
		t.Fatalf("habitat did not sustain cycles: %+v", st.Habitat)
	}
	if got := st.Habitat.Moves + st.Habitat.Forages + st.Habitat.Eats; got != uint64(len(actions)) {
		t.Fatalf("action counter sum %d != action events %d", got, len(actions))
	}

	replayed, _, _ := core.Reduce(cfg, core.NewState(), all)
	if !reflect.DeepEqual(replayed, st) {
		t.Fatalf("habitat log replay diverged from live state\nlive=%+v\nreplay=%+v", st.Habitat, replayed.Habitat)
	}
	if !core.StageValid(replayed.Stage) {
		t.Fatalf("habitat actions corrupted stage: %q", replayed.Stage)
	}
}

func TestHabitatSkipsBusyTick(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "busy", SoftIdentity: "curious"}})
	st.PendingNotice = "novel-hash"
	st.Habitat = &habitat.State{
		Place:      habitat.PlaceDen,
		Hunger:     0.1,
		GroveYield: 1,
		RegrowS:    habitat.GroveRegrowS - 10,
	}
	next, emitted, reqs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(time.Second)}})
	if len(reqs) != 1 {
		t.Fatalf("pending notice should request one journal effect, got %+v", reqs)
	}
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			t.Fatal("habitat action emitted on a busy cognitive tick")
		}
	}
	if next.Habitat == nil || next.Habitat.Moves != 0 || next.Habitat.Forages != 0 {
		t.Fatalf("busy tick changed habitat actions: %+v", next.Habitat)
	}
	if next.Habitat.Hunger <= 0.1 || next.Habitat.GroveYield != habitat.GroveCap || next.Habitat.RegrowS != 0 {
		t.Fatalf("busy tick did not advance habitat time: %+v", next.Habitat)
	}
}

func TestHabitatSkipsActiveAsyncTick(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "async-busy", SoftIdentity: "curious"}})
	st.ActiveEffectID = "e-0123456789abcdef"
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 500, Dt: int64(500 * time.Millisecond)}})
	if next.Habitat == nil || next.Habitat.Moves != 0 || next.Habitat.Forages != 0 {
		t.Fatalf("tick with active async effect changed habitat: %+v", next.Habitat)
	}
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			t.Fatal("habitat action emitted while async effect is active")
		}
	}
}

func TestHabitatPendingThinkAllowsBodyAction(t *testing.T) {
	cfg := habitatConfig()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "think-hab", SoftIdentity: "curious"}})
	tid := "t-0123456789abcdef"
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.ThinkRequested{
		ID: tid, RequestTick: 1, DeadlineMs: 100_000, NextDueAwakeS: 10,
	}})
	st.AwakeSeconds = 20
	next, emitted, reqs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	if len(reqs) != 0 {
		t.Fatalf("pending think should not request effects: %+v", reqs)
	}
	habActions := 0
	thinkReq := false
	for _, ev := range emitted {
		switch ev.(type) {
		case core.HabitatAction:
			habActions++
		case core.ThinkRequested:
			thinkReq = true
		}
	}
	if habActions != 1 || thinkReq {
		t.Fatalf("pending think tick emitted habitat=%d thinkReq=%v", habActions, thinkReq)
	}
	if next.Habitat == nil || next.Habitat.Moves != 0 {
		t.Fatalf("action should await its fold: %+v", next.Habitat)
	}
	folded, _, _ := core.Reduce(cfg, next, emitted)
	if folded.Habitat == nil || folded.Habitat.Moves != 1 {
		t.Fatalf("folded habitat action not applied: %+v", folded.Habitat)
	}
}

func TestHabitatTimeScaleAndTransitionTicks(t *testing.T) {
	cfg := habitatConfig()
	cfg.TimeScale = 2
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "scale-hab", SoftIdentity: "curious"}})
	st.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: 0.1, GroveYield: habitat.GroveCap}
	next, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(time.Second)}})
	want := 0.1 + habitat.HungerRatePerS*1*cfg.TimeScale
	if math.Abs(next.Habitat.Hunger-want) > 1e-12 {
		t.Fatalf("time-scale hunger = %v, want %v", next.Habitat.Hunger, want)
	}

	sleepCfg := habitatConfig()
	sleeper, _, _ := core.Reduce(sleepCfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "onset-hab", SoftIdentity: "curious"}})
	sleeper.Energy.Deficit = sleepCfg.EnergySleepAt + 0.01
	sleeper.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: 0.1, GroveYield: habitat.GroveCap}
	slept, _, _ := core.Reduce(sleepCfg, sleeper, []core.Event{core.Tick{Ts: 1000, Dt: int64(time.Second)}})
	if slept.Mode != core.ModeAsleep {
		t.Fatalf("sleep-onset tick did not enter sleep: mode=%v", slept.Mode)
	}
	if slept.Habitat.Hunger <= 0.1 {
		t.Fatalf("sleep-onset tick should advance hunger while starting awake: %+v", slept.Habitat)
	}
}

func TestHabitatInvalidStateTickSuppressesAction(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "corrupt-hab", SoftIdentity: "curious"}})
	st.Habitat = &habitat.State{
		Place:      habitat.PlaceDen,
		Hunger:     0.9,
		Carrying:   habitat.CarryCap + 1,
		GroveYield: habitat.GroveCap,
	}
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			t.Fatalf("invalid persisted habitat state emitted %T", ev)
		}
	}
	if next.Habitat == nil || !habitat.Valid(*next.Habitat) {
		t.Fatalf("invalid state should be repaired after Tick: %+v", next.Habitat)
	}
	recovered, emitted, _ := core.Reduce(cfg, next, []core.Event{core.Tick{Ts: 2000, Dt: int64(500 * time.Millisecond)}})
	foundEat := false
	for _, ev := range emitted {
		if ha, ok := ev.(core.HabitatAction); ok && ha.Action == habitat.ActionEat {
			foundEat = true
		}
	}
	if !foundEat {
		t.Fatalf("repaired awake habitat did not resume actions: %+v", emitted)
	}
	folded, _, _ := core.Reduce(cfg, recovered, emitted)
	if folded.Habitat == nil || folded.Habitat.Eats != 1 {
		t.Fatalf("recovered eat action did not fold: %+v", folded.Habitat)
	}
}

func TestHabitatSameTickRegrowActionSurvivesFilter(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "regrow-hab", SoftIdentity: "curious"}})
	st.Habitat = &habitat.State{
		Place:      habitat.PlaceGrove,
		Hunger:     0.5,
		GroveYield: 0,
		RegrowS:    habitat.GroveRegrowS - 10,
	}
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(time.Second)}})
	foundForage := false
	for _, ev := range emitted {
		if ha, ok := ev.(core.HabitatAction); ok && ha.Action == habitat.ActionForage {
			foundForage = true
		}
	}
	if !foundForage {
		t.Fatalf("same-tick regrow Forage action was dropped: emitted=%+v next=%+v", emitted, next.Habitat)
	}
	folded, _, _ := core.Reduce(cfg, next, emitted)
	if folded.Habitat == nil || folded.Habitat.Carrying != 1 || folded.Habitat.Forages != 1 || folded.Habitat.GroveYield != 0 {
		t.Fatalf("same-tick regrow action folded = %+v", folded.Habitat)
	}
}

func TestHabitatBatchFilterDropsTerminalActions(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "batch-terminal", SoftIdentity: "curious"}})
	for _, tc := range []struct {
		name string
		ev   core.Event
	}{
		{"halted", core.Halted{Reason: core.HaltVeto}},
		{"dead", core.Dead{Ts: 2, Reason: core.HaltSignal}},
		{"effect-failed", core.EffectDone{ID: "e-0123456789abcdef", OK: false}},
		{"outcome-unknown", core.OutcomeUnknown{ID: "e-0123456789abcdef", Reason: "lost"}},
		{"degraded-4", core.Degraded{Level: 4, SinceMs: 1, Reason: "test"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next, emitted, _ := core.Reduce(cfg, st, []core.Event{
				core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
				tc.ev,
			})
			for _, ev := range emitted {
				if _, ok := ev.(core.HabitatAction); ok {
					t.Fatalf("batch ending %s emitted habitat action: %+v", tc.name, emitted)
				}
			}
			if next.Habitat != nil && next.Habitat.Moves != 0 {
				t.Fatalf("batch ending %s applied stale action: %+v", tc.name, next.Habitat)
			}
		})
	}
}

func TestHabitatZeroDTRepairsAndInitializes(t *testing.T) {
	cfg := habitatConfig()
	next, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Tick{Ts: 1, Dt: 0}})
	if next.Habitat == nil || !habitat.Valid(*next.Habitat) {
		t.Fatalf("zero-dt Tick did not lazily initialize valid habitat: %+v", next.Habitat)
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "zero-hab", SoftIdentity: "curious"}})
	st.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: math.NaN(), Carrying: habitat.CarryCap + 1, GroveYield: habitat.GroveCap}
	repaired, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 2, Dt: 0}})
	if repaired.Habitat == nil || !habitat.Valid(*repaired.Habitat) {
		t.Fatalf("zero-dt Tick did not repair invalid habitat: %+v", repaired.Habitat)
	}
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			t.Fatalf("zero-dt invalid-state tick emitted action: %+v", emitted)
		}
	}
}

func TestHabitatNoopTickKeepsPointer(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "noop-hab", SoftIdentity: "curious"}})
	st.Mode = core.ModeAsleep
	st.Stage = core.StageAsleepResting
	st.Energy.Deficit = 0.9
	st.AsleepSeconds = 0
	before := st.Habitat
	next, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(time.Second)}})
	if next.Mode != core.ModeAsleep {
		t.Fatalf("no-op sleeping tick woke unexpectedly: mode=%v", next.Mode)
	}
	if next.Habitat != before {
		t.Fatalf("no-op habitat advance replaced the state pointer: before=%p after=%p", before, next.Habitat)
	}
	if before.Place != habitat.PlaceDen || before.Hunger != habitat.HungerThreshold || before.GroveYield != habitat.GroveCap {
		t.Fatalf("no-op tick mutated habitat: %+v", before)
	}
}

func TestHabitatMultiTickBatchEmitsOneCoherentAction(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "batch-awake", SoftIdentity: "curious"}})
	batch := []core.Event{
		core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
		core.Tick{Ts: 2, Dt: int64(500 * time.Millisecond)},
	}
	next, emitted, _ := core.Reduce(cfg, st, batch)
	var got []core.HabitatAction
	for _, ev := range emitted {
		if ha, ok := ev.(core.HabitatAction); ok {
			got = append(got, ha)
		}
	}
	if len(got) != 1 || got[0].Action != habitat.ActionMove {
		t.Fatalf("two awake ticks emitted %+v, want one Move from last Tick", got)
	}
	folded, _, _ := core.Reduce(cfg, next, emitted)
	if folded.Habitat == nil || folded.Habitat.Place != habitat.PlaceGrove || folded.Habitat.Moves != 1 ||
		folded.Habitat.Forages != 0 || folded.Habitat.Eats != 0 {
		t.Fatalf("batch folded habitat = %+v", folded.Habitat)
	}

	atGrove, _, _ := core.Reduce(cfg, st, []core.Event{core.HabitatAction{Action: habitat.ActionMove}})
	atGrove.Habitat.Hunger = 0.5
	atGrove.Habitat.GroveYield = 1
	nextGrove, emittedGrove, _ := core.Reduce(cfg, atGrove, batch)
	got = nil
	for _, ev := range emittedGrove {
		if ha, ok := ev.(core.HabitatAction); ok {
			got = append(got, ha)
		}
	}
	if len(got) != 1 || got[0].Action != habitat.ActionForage {
		t.Fatalf("grove batch emitted %+v, want one Forage (no stale duplicate)", got)
	}
	foldedGrove, _, _ := core.Reduce(cfg, nextGrove, emittedGrove)
	if foldedGrove.Habitat == nil || foldedGrove.Habitat.Forages != 1 || foldedGrove.Habitat.Moves != 1 || foldedGrove.Habitat.Carrying != 1 {
		t.Fatalf("grove batch folded habitat = %+v", foldedGrove.Habitat)
	}
}

func TestHabitatMultiTickBatchDropsUnfoldedActions(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "batch-hab", SoftIdentity: "curious"}})
	st.Energy.Deficit = cfg.EnergySleepAt - 0.01

	_, firstEmitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)}})
	foundMove := false
	for _, ev := range firstEmitted {
		if _, ok := ev.(core.HabitatAction); ok {
			foundMove = true
		}
	}
	if !foundMove {
		t.Fatalf("fixture expected quiet Tick 1 to emit a habitat action: %+v", firstEmitted)
	}

	next, emitted, _ := core.Reduce(cfg, st, []core.Event{
		core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
		core.Tick{Ts: 2, Dt: int64(60 * time.Second)},
	})
	if next.Mode != core.ModeAsleep {
		t.Fatalf("fixture expected Tick 2 to enter sleep: mode=%v", next.Mode)
	}
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			t.Fatalf("batch ending asleep logged un-foldable habitat action: %+v", emitted)
		}
	}
	folded, _, _ := core.Reduce(cfg, next, emitted)
	if folded.Habitat == nil || folded.Habitat.Moves != 0 || folded.Habitat.Place != habitat.PlaceDen {
		t.Fatalf("folded batch diverged: emitted=%+v habitat=%+v", emitted, folded.Habitat)
	}
}

func TestHabitatEnabledTickLazyInit(t *testing.T) {
	cfg := habitatConfig()
	next, emitted, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)}})
	if next.Habitat == nil || !habitat.Valid(*next.Habitat) || next.Habitat.Place != habitat.PlaceDen {
		t.Fatalf("enabled Tick did not initialize habitat: %+v", next.Habitat)
	}
	if len(emitted) != 1 {
		t.Fatalf("expected one emitted habitat action, got %+v", emitted)
	}
	if _, ok := emitted[0].(core.HabitatAction); !ok {
		t.Fatalf("expected HabitatAction, got %T", emitted[0])
	}
	folded, _, _ := core.Reduce(cfg, next, emitted)
	if folded.Habitat == nil || folded.Habitat.Place != habitat.PlaceGrove || folded.Habitat.Moves != 1 {
		t.Fatalf("lazy-init habitat action not folded: %+v", folded.Habitat)
	}
}

func TestHabitatSleepWakeContract(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "sleep-hab", SoftIdentity: "curious"}})
	st.Mode = core.ModeAsleep
	st.Stage = core.StageAsleepResting
	st.Energy.Deficit = 0.9
	st.AsleepSeconds = 0
	st.Habitat = &habitat.State{
		Place:      habitat.PlaceDen,
		Hunger:     0.1,
		GroveYield: 1,
		RegrowS:    habitat.GroveRegrowS - 10,
	}
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(time.Second)}})
	if next.Mode != core.ModeAsleep {
		t.Fatalf("sleeping tick unexpectedly woke: mode=%v", next.Mode)
	}
	if next.Habitat.Hunger != 0.1 {
		t.Fatalf("hunger advanced while asleep: %+v", next.Habitat)
	}
	if next.Habitat.GroveYield != habitat.GroveCap || next.Habitat.RegrowS != 0 {
		t.Fatalf("grove did not regrow while asleep: %+v", next.Habitat)
	}
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			t.Fatal("asleep tick emitted a habitat action")
		}
	}

	awake := next.Clone()
	awake.Mode = core.ModeAwake
	awake.Stage = core.StageAwakeExploring
	awake.Energy.Deficit = 0
	awake.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: 0.1, GroveYield: habitat.GroveCap}
	after, _, _ := core.Reduce(cfg, awake, []core.Event{core.Tick{Ts: 2000, Dt: int64(time.Second)}})
	if after.Habitat.Hunger <= 0.1 {
		t.Fatalf("awake tick did not raise hunger: %+v", after.Habitat)
	}

	waking := awake.Clone()
	waking.Mode = core.ModeAsleep
	waking.Stage = core.StageAsleepResting
	waking.Energy.Deficit = 0.25
	waking.AsleepSeconds = 0
	waking.Habitat.Hunger = 0.1
	woken, _, _ := core.Reduce(cfg, waking, []core.Event{core.Tick{Ts: 3000, Dt: int64(time.Second)}})
	if woken.Mode != core.ModeAwake {
		t.Fatalf("rested sleeper did not wake: mode=%v", woken.Mode)
	}
	if woken.Habitat.Hunger != 0.1 {
		t.Fatalf("wake tick must not apply awake hunger step before waking: %+v", woken.Habitat)
	}
}

func TestHabitatCloneJSONAndStage(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "hab-cow", SoftIdentity: "curious"}})
	moved, _, _ := core.Reduce(cfg, st, []core.Event{core.HabitatAction{Action: habitat.ActionMove}})
	clone := moved.Clone()
	clone.Habitat.Moves = 99
	clone.Habitat.Place = habitat.PlaceDen
	if moved.Habitat.Moves != 1 || moved.Habitat.Place != habitat.PlaceGrove {
		t.Fatalf("Clone aliased habitat state: original=%+v clone=%+v", moved.Habitat, clone.Habitat)
	}
	b, err := json.Marshal(moved)
	if err != nil {
		t.Fatal(err)
	}
	var round core.State
	if err := json.Unmarshal(b, &round); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(round, moved) {
		t.Fatalf("habitat state JSON roundtrip mismatch\n got=%+v\nwant=%+v", round.Habitat, moved.Habitat)
	}
	if !core.StageValid(moved.Stage) || moved.Stage != core.StageAwakeExploring {
		t.Fatalf("habitat action changed awake stage: %q", moved.Stage)
	}
}

func TestHabitatNegativeZeroRepairReplacesState(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "negzero-hab", SoftIdentity: "curious"}})
	st.Mode = core.ModeAsleep
	st.Stage = core.StageAsleepResting
	st.Energy.Deficit = 0.9
	st.AsleepSeconds = 0
	negZero := math.Copysign(0, -1)
	st.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: negZero, GroveYield: habitat.GroveCap}
	before := st.Habitat
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(time.Second)}})
	if next.Mode != core.ModeAsleep {
		t.Fatalf("asleep tick woke unexpectedly: mode=%v", next.Mode)
	}
	if next.Habitat == before {
		t.Fatalf("negative-zero repair reused the invalid state pointer: %+v", next.Habitat)
	}
	if next.Habitat == nil || !habitat.Valid(*next.Habitat) || math.Signbit(next.Habitat.Hunger) {
		t.Fatalf("negative-zero repair did not canonicalize state: %+v", next.Habitat)
	}
	if !math.Signbit(before.Hunger) {
		t.Fatalf("repair mutated the input habitat state: %+v", before)
	}
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			t.Fatalf("invalid-state repair tick emitted a habitat action: %+v", emitted)
		}
	}
}

func TestHabitatBatchUsesPostInputBodyDecision(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "coherent-hab", SoftIdentity: "curious"}})
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{
		core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
		core.HabitatAction{Action: habitat.ActionMove},
	})
	actions := make([]core.HabitatAction, 0, 1)
	for _, ev := range emitted {
		if ha, ok := ev.(core.HabitatAction); ok {
			actions = append(actions, ha)
		}
	}
	if len(actions) != 1 || actions[0].Action != habitat.ActionForage {
		t.Fatalf("batch body action = %+v, want one Forage from post-input grove state", actions)
	}
	if next.Habitat == nil || next.Habitat.Place != habitat.PlaceGrove || next.Habitat.Moves != 1 || next.Habitat.Forages != 0 {
		t.Fatalf("post-input state before emitted fold = %+v", next.Habitat)
	}
	folded, _, _ := core.Reduce(cfg, next, emitted)
	if folded.Habitat == nil || folded.Habitat.Moves != 1 || folded.Habitat.Forages != 1 ||
		folded.Habitat.Carrying != 1 || folded.Habitat.GroveYield != habitat.GroveCap-1 {
		t.Fatalf("folded coherent batch habitat = %+v", folded.Habitat)
	}
}

func TestHabitatUnknownInputActionWithTick(t *testing.T) {
	cfg := habitatConfig()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "unknown-act", SoftIdentity: "curious"}})
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{
		core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
		core.HabitatAction{Action: habitat.Action(99)},
	})
	actions := make([]core.HabitatAction, 0, 1)
	for _, ev := range emitted {
		if ha, ok := ev.(core.HabitatAction); ok {
			actions = append(actions, ha)
		}
	}
	if len(actions) != 1 || actions[0].Action != habitat.ActionMove {
		t.Fatalf("unknown input action batch emitted = %+v, want one Move", actions)
	}
	if next.Habitat == nil || next.Habitat.Place != habitat.PlaceDen || next.Habitat.Moves != 0 {
		t.Fatalf("unknown input action changed state: %+v", next.Habitat)
	}
}
