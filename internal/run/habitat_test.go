package run_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/shell/store"
)

func TestRunnerQuietTickLogsHabitatAction(t *testing.T) {
	h := newHarness(t)
	h.cfg.HabitatEnabled = true
	h.sess.Cfg = h.cfg
	r := h.runner()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if h.sess.St.Habitat == nil || h.sess.St.Habitat.Place != habitat.PlaceGrove || h.sess.St.Habitat.Moves != 1 {
		t.Fatalf("quiet tick did not apply habitat move: %+v", h.sess.St.Habitat)
	}
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range recs {
		if ha, ok := rec.Event.(core.HabitatAction); ok && ha.Action == habitat.ActionMove {
			found = true
		}
	}
	if !found {
		t.Fatalf("habitat action not logged: %+v", recs)
	}
}

func TestRunnerBusyTickSkipsHabitatAction(t *testing.T) {
	h := newHarness(t)
	h.cfg.HabitatEnabled = true
	h.sess.Cfg = h.cfg
	inbox := filepath.Join(h.world, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "novel.txt"), []byte("new thing"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.runner()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if h.sess.St.Habitat == nil || h.sess.St.Habitat.Moves != 0 || h.sess.St.Habitat.Forages != 0 {
		t.Fatalf("busy tick acted in habitat: %+v", h.sess.St.Habitat)
	}
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if _, ok := rec.Event.(core.HabitatAction); ok {
			t.Fatalf("busy tick logged habitat action: %+v", rec)
		}
	}
}

func TestRunnerHabitatFsyncCadence(t *testing.T) {
	h := newHarness(t)
	h.cfg.HabitatEnabled = true
	h.sess.Cfg = h.cfg
	r := h.runner()
	before := h.store.Syncs()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("action tick: %v", err)
	}
	if got := h.store.Syncs() - before; got != 1 {
		t.Fatalf("habitat action tick fsyncs = %d, want 1", got)
	}
	h.sess.St.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: 0.1, GroveYield: habitat.GroveCap}
	h.clk.Advance(500 * time.Millisecond)
	before = h.store.Syncs()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("quiet tick: %v", err)
	}
	if got := h.store.Syncs() - before; got != 0 {
		t.Fatalf("quiet habitat tick fsyncs = %d, want 0", got)
	}
	h.sess.St.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: 0.36, GroveYield: habitat.GroveCap}
	h.clk.Advance(500 * time.Millisecond)
	before = h.store.Syncs()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("second action tick: %v", err)
	}
	if got := h.store.Syncs() - before; got != 1 {
		t.Fatalf("second action tick fsyncs = %d, want 1", got)
	}
}
