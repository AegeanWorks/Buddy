package run_test

import (
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

// Perf gate: an unchanged 200-file inbox must not blow the 500 ms heartbeat.
// Warm tick hashes the files; steady-state ticks are stat-only and must stay far
// below the plan's hard "no non-effect tick > 100 ms" gate.
func TestPerceiveSteadyStateBudgetGate(t *testing.T) {
	h := newHarness(t)
	payload := make([]byte, 16*1024)
	for i := range payload {
		payload[i] = byte('a' + i%26)
	}
	for i := 0; i < 200; i++ {
		name := filepath.Join(h.world, "inbox", "f"+string(rune('a'+i/26))+string(rune('a'+i%26))+".txt")
		if err := os.WriteFile(name, payload, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h.cfg.FilesPerScan = 200 // one warm scan hashes all 200, so steady-state is stat-only
	r := h.runner()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(500 * time.Millisecond)

	if testing.Short() {
		t.Skip("perf gate skipped under -short")
	}
	durs := make([]time.Duration, 0, 50)
	for i := 0; i < 50; i++ {
		start := time.Now()
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatal(err)
		}
		durs = append(durs, time.Since(start))
		h.clk.Advance(500 * time.Millisecond)
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	p50 := durs[len(durs)/2]
	p99 := durs[(len(durs)-1)*99/100]
	worst := durs[len(durs)-1]
	if p99 > 100*time.Millisecond || worst > 100*time.Millisecond {
		t.Fatalf("steady-state non-effect tick p99 %s worst %s exceeds 100 ms hard gate", p99, worst)
	}
	if r.Stalls() != 0 || h.sess.St.BudgetTrips != 0 {
		t.Fatalf("steady-state gate must not stall or trip budget: stalls=%d trips=%d", r.Stalls(), h.sess.St.BudgetTrips)
	}
	t.Logf("steady-state tick p50 %s p99 %s worst %s over 50 ticks; stalls=%d budget_trips=%d",
		p50, p99, worst, r.Stalls(), h.sess.St.BudgetTrips)
}

// Perf gate: replaying a 4000-tick log must stay under the 2 s boot budget.
func TestReplayBootBudgetGate(t *testing.T) {
	if testing.Short() {
		t.Skip("perf gate skipped under -short")
	}
	h := newHarness(t)
	r := h.runner()
	for i := 0; i < 4000; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatal(err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	logPath := filepath.Join(h.root, "state", "events.log")
	// Time the REAL boot read path: read + chain verify + decode + fold.
	start := time.Now()
	recs, err := store.ReadSequenced(logPath)
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		evs = append(evs, rec.Event)
	}
	if len(evs) < 4000 {
		t.Fatalf("expected a large log, got %d events", len(evs))
	}
	_, _, _ = core.Reduce(h.cfg, core.NewState(), evs)
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("boot read+replay of %d events took %s (> 2 s budget)", len(evs), d)
	} else {
		t.Logf("boot read+replay of %d events: %s", len(evs), d)
	}
}
