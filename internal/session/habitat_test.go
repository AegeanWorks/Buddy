package session_test

import (
	"reflect"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/session"
)

func habitatSession(t *testing.T) (config.Config, *session.Session) {
	t.Helper()
	cfg := config.Default()
	cfg.HabitatEnabled = true
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "session-hab", SoftIdentity: "curious"}})
	return cfg, session.New(cfg, st)
}

func countHabitat(emitted []core.Event) int {
	n := 0
	for _, ev := range emitted {
		if _, ok := ev.(core.HabitatAction); ok {
			n++
		}
	}
	return n
}

func TestPreviewHabitatSingleAndBatchParity(t *testing.T) {
	cfg, sess := habitatSession(t)
	before := sess.St.Clone()
	next, emitted, _ := sess.Preview([]core.Event{core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)}})
	if !reflect.DeepEqual(sess.St, before) {
		t.Fatal("habitat Preview mutated the session before Commit")
	}
	if countHabitat(emitted) != 1 || next.Habitat == nil || next.Habitat.Moves != 1 || next.Habitat.Place != habitat.PlaceGrove {
		t.Fatalf("single-tick Preview habitat: emitted=%+v next=%+v", emitted, next.Habitat)
	}

	cfg, sess = habitatSession(t)
	before = sess.St.Clone()
	batch := []core.Event{
		core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
		core.Tick{Ts: 2, Dt: int64(500 * time.Millisecond)},
	}
	next, emitted, _ = sess.Preview(batch)
	if !reflect.DeepEqual(sess.St, before) {
		t.Fatal("multi-tick habitat Preview mutated the session before Commit")
	}
	if countHabitat(emitted) != 1 {
		t.Fatalf("multi-tick Preview emitted %d habitat actions: %+v", countHabitat(emitted), emitted)
	}
	if next.Habitat == nil || next.Habitat.Moves != 1 || next.Habitat.Place != habitat.PlaceGrove || next.Habitat.Forages != 0 {
		t.Fatalf("multi-tick Preview folded habitat = %+v", next.Habitat)
	}
	direct, _, _ := core.Reduce(cfg, before, batch)
	direct, _, _ = core.Reduce(cfg, direct, emitted)
	if !reflect.DeepEqual(next, direct) {
		t.Fatalf("Preview/fold parity diverged:\npreview=%+v\ndirect=%+v", next, direct)
	}

	cfg, sess = habitatSession(t)
	sess.St.Energy.Deficit = cfg.EnergySleepAt - 0.01
	before = sess.St.Clone()
	next, emitted, _ = sess.Preview([]core.Event{
		core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
		core.Tick{Ts: 2, Dt: int64(60 * time.Second)},
	})
	if !reflect.DeepEqual(sess.St, before) {
		t.Fatal("asleep-end Preview mutated the session before Commit")
	}
	if next.Mode != core.ModeAsleep || countHabitat(emitted) != 0 {
		t.Fatalf("asleep-end Preview: mode=%v emitted=%+v", next.Mode, emitted)
	}
	if next.Habitat == nil || next.Habitat.Moves != 0 || !habitat.Valid(*next.Habitat) {
		t.Fatalf("asleep-end Preview habitat = %+v", next.Habitat)
	}
}

func TestPreviewHabitatMixedInputTickAndActionCoherent(t *testing.T) {
	cfg, sess := habitatSession(t)
	batch := []core.Event{
		core.Tick{Ts: 1, Dt: int64(500 * time.Millisecond)},
		core.HabitatAction{Action: habitat.ActionMove},
	}
	next, emitted, _ := sess.Preview(batch)
	var actions []habitat.Action
	for _, ev := range emitted {
		if ha, ok := ev.(core.HabitatAction); ok {
			actions = append(actions, ha.Action)
		}
	}
	if len(actions) != 1 || actions[0] != habitat.ActionForage {
		t.Fatalf("mixed batch emitted habitat actions = %v, want [forage]", actions)
	}
	if next.Habitat == nil || next.Habitat.Place != habitat.PlaceGrove || next.Habitat.Moves != 1 ||
		next.Habitat.Forages != 1 || next.Habitat.Carrying != 1 || next.Habitat.GroveYield != habitat.GroveCap-1 {
		t.Fatalf("mixed batch Preview habitat = %+v", next.Habitat)
	}
	logged := append(append([]core.Event{}, batch...), emitted...)
	replayed, _, _ := core.Reduce(cfg, sess.St, logged)
	if !reflect.DeepEqual(next, replayed) {
		t.Fatalf("mixed batch logged replay diverged:\npreview=%+v\nreplay=%+v", next.Habitat, replayed.Habitat)
	}
}
