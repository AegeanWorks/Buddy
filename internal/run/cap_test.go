package run_test

import (
	"io"
	"os"
	"strings"
	"testing"
	"time"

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

// The log-size cap warns once on stderr at 75% before it halts at 100%.
func TestLogCapWarnsAt75Percent(t *testing.T) {
	h := newHarness(t)
	h.cfg.SnapshotRecords = 0
	current := h.store.Bytes()
	if current <= 0 {
		t.Fatalf("expected non-empty genesis log, got %d bytes", current)
	}
	h.cfg.MaxLogBytes = current * 10
	r := h.runner()

	old := os.Stderr
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = pw
	defer func() { os.Stderr = old }()
	var haltErr error
	for i := 0; i < 100; i++ {
		if ep := r.Tick(h.clk.Now()); ep != nil {
			haltErr = ep
			break
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	_ = pw.Close()
	os.Stderr = old
	out, _ := io.ReadAll(pr)
	_ = pr.Close()
	if haltErr == nil {
		t.Fatal("expected the cap to halt within 100 ticks")
	}
	if !strings.Contains(string(out), "max_log_bytes") || !strings.Contains(string(out), "warning:") {
		t.Fatalf("expected a 75%% log-cap warning on stderr, got %q", out)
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
