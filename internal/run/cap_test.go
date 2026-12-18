package run_test

import (
	"testing"

	"buddy/internal/core"
)

// MaxLogBytes must stop a run before it fills the disk: the runner returns a
// halt error once the store exceeds the cap, and halting is idempotent.
func TestLogSizeCapHalts(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxLogBytes = 1     // tiny cap: exceeded after the genesis/seed writes
	h.cfg.SnapshotRecords = 0 // rotation disabled: the cap must halt as before
	r := h.runner()

	if err := r.Tick(h.clk.Now()); err == nil {
		t.Fatalf("expected a halt error once log exceeds MaxLogBytes")
	}
	if h.sess.St.Mode != core.ModeHalt {
		t.Fatalf("expected Halt mode, got %d", h.sess.St.Mode)
	}
	// Halting again must not keep appending Halted records.
	seqBefore := h.store.LastSeq()
	if err := r.Tick(h.clk.Now()); err == nil {
		t.Fatalf("expected repeated halt error")
	}
	if h.store.LastSeq() != seqBefore {
		t.Fatalf("halt not idempotent: log grew from %d to %d", seqBefore, h.store.LastSeq())
	}
}

// A halted/sealed organism must refuse ticks: no appends, no state change.
func TestTickRefusedWhileHalted(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	// Force halt through the reducer by appending Halted via the runner? Simpler:
	// drive the session state via Reduce on a Halted event.
	h.sess.St, _, _ = core.Reduce(h.cfg, h.sess.St, []core.Event{core.Halted{Reason: core.HaltVeto}})
	seqBefore := h.store.LastSeq()
	if err := r.Tick(h.clk.Now()); err == nil {
		t.Fatalf("expected Tick to refuse a halted organism")
	}
	if h.store.LastSeq() != seqBefore {
		t.Fatalf("halted tick must not append: %d -> %d", seqBefore, h.store.LastSeq())
	}
}
