package run_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

// Over-budget work must be visible: each over-budget tick logs a BudgetTrip and
// climbs the degradation ladder, halting at rung 4 instead of silently thrashing.
func TestDegradationLadderClimbsAndHalts(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	r.SetWorkBudget(-1)

	for i := 0; i < 3; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if r.DegradeLevel() != 3 {
		t.Fatalf("expected level 3 after 3 trips, got %d", r.DegradeLevel())
	}
	if err := r.Tick(h.clk.Now()); err == nil {
		t.Fatalf("expected halt at ladder rung 4")
	}
	if h.sess.St.Mode != core.ModeHalt {
		t.Fatalf("expected Halt mode, got %d", h.sess.St.Mode)
	}
	if h.sess.St.BudgetTrips != 4 {
		t.Fatalf("expected 4 logged BudgetTrips, got %d", h.sess.St.BudgetTrips)
	}
	if h.sess.St.DegradedCount != 4 {
		t.Fatalf("expected 4 Degraded records (incl. rung 4), got %d", h.sess.St.DegradedCount)
	}
	if h.sess.St.DegLevel != 4 {
		t.Fatalf("expected folded DegLevel 4, got %d", h.sess.St.DegLevel)
	}
	if r.DegradeLevel() != 4 {
		t.Fatalf("expected level 4, got %d", r.DegradeLevel())
	}
}

// A ladder reaction rides in one group: a trip is immediately followed by its
// Degraded record (and rung 4 adds Halted in the same group), so no crash window
// can persist the counter without the protective rung response.
func TestDegradationTripEventsAreAdjacent(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	r.SetWorkBudget(-1)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(h.root, "state", "events.log")
	recs, err := store.ReadSequenced(logPath)
	if err != nil {
		t.Fatal(err)
	}
	n := len(recs)
	if n < 2 || recs[n-2].Kind != "BudgetTrip" || recs[n-1].Kind != "Degraded" {
		t.Fatalf("trip reaction not adjacent: tail=%v", recs)
	}
	for i := 0; i < 10; i++ {
		h.clk.Advance(500 * time.Millisecond)
		if err := r.Tick(h.clk.Now()); err != nil {
			break
		}
	}
	recs, err = store.ReadSequenced(logPath)
	if err != nil {
		t.Fatal(err)
	}
	n = len(recs)
	if n < 3 || recs[n-3].Kind != "BudgetTrip" || recs[n-2].Kind != "Degraded" || recs[n-1].Kind != "Halted" {
		t.Fatalf("rung-4 group not adjacent trip/degraded/halted: tail=%v", recs[max(0, n-4):])
	}
}

// Healthy ticks walk back down the ladder after DegradeRecoverTicks in a row,
// logging Recovered each step.
func TestDegradationLadderRecovers(t *testing.T) {
	h := newHarness(t)
	h.cfg.DegradeRecoverTicks = 3
	r := h.runner()

	r.SetWorkBudget(-1)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(500 * time.Millisecond)
	if r.DegradeLevel() != 1 {
		t.Fatalf("expected level 1 after trip, got %d", r.DegradeLevel())
	}

	r.SetWorkBudget(time.Hour)
	for i := 0; i < 3; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatal(err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if r.DegradeLevel() != 0 {
		t.Fatalf("expected recovery to level 0, got %d", r.DegradeLevel())
	}
	if h.sess.St.RecoveredCount != 1 {
		t.Fatalf("expected 1 Recovered record, got %d", h.sess.St.RecoveredCount)
	}
	if h.sess.St.DegLevel != 0 {
		t.Fatalf("expected folded DegLevel 0, got %d", h.sess.St.DegLevel)
	}
}

// Level 1 coalesces shell ticks (doubles cadence) while higher rungs leave the
// schedule alone; level 0 keeps the base cadence.
func TestDegradationCadence(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	base := 500 * time.Millisecond
	if got := r.Cadence(base); got != base {
		t.Fatalf("healthy cadence = %s, want %s", got, base)
	}
	r.SetWorkBudget(-1)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if got := r.Cadence(base); got != 2*base {
		t.Fatalf("level-1 cadence = %s, want %s", got, 2*base)
	}
}

// Under level >= 2 perceive is rate-limited, never disabled: the organism must
// still notice a novel item (no zombie that cannot see its world).
func TestDegradationRateLimitsPerceiveButStillSenses(t *testing.T) {
	h := newHarness(t)
	h.cfg.DegradeRecoverTicks = 1000
	r := h.runner()
	r.SetWorkBudget(-1)
	for i := 0; i < 2; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatal(err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if r.DegradeLevel() != 2 {
		t.Fatalf("expected level 2, got %d", r.DegradeLevel())
	}
	r.SetWorkBudget(time.Hour)
	if err := os.WriteFile(filepath.Join(h.world, "inbox", "seen.txt"), []byte("novel under pressure"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatal(err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if h.sess.St.LastNoticed == "" {
		t.Fatal("organism at level 2 never sensed a novel item (zombie)")
	}
}

// Degradation events must keep live state equal to fold(log).
func TestDegradationReplayEquality(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	r.SetWorkBudget(-1)
	for i := 0; i < 2; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatal(err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	r.SetWorkBudget(time.Hour)
	if err := os.WriteFile(filepath.Join(h.world, "inbox", "n.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatal(err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		evs = append(evs, rec.Event)
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatalf("live state differs from replay\n live=%+v\n replay=%+v", h.sess.St, replayed)
	}
}

// Level 3 (disable optional analysis) stops arming new forecasts, and returning to
// healthy resumes them. Self-tuning is gated the same way.
func TestDegradationLevel3DisablesOptionalAnalysis(t *testing.T) {
	h := newHarness(t)
	h.cfg.DegradeRecoverTicks = 1000
	r := h.runner()
	h.sess.St.DegLevel = 3
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(500 * time.Millisecond)
	if h.sess.St.PredPending {
		t.Fatal("level 3 must not arm a new forecast")
	}
	h.sess.St.DegLevel = 0
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if !h.sess.St.PredPending {
		t.Fatal("healthy level must arm a forecast again")
	}
}

// Rung-4 climb appends Degraded{4} + Halted{HaltBudget} as one group, and the
// fold clears any pending forecast (no spurious post-resume miss).
func TestDegradationRung4RecordsHaltedAndClearsPredPending(t *testing.T) {
	h := newHarness(t)
	h.sess.St.PredPending = true
	r := h.runner()
	r.SetWorkBudget(-1)
	for i := 0; i < 4; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			if i < 3 {
				t.Fatalf("tick %d: unexpected halt: %v", i, err)
			}
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if h.sess.St.Mode != core.ModeHalt || h.sess.St.DegLevel != 4 {
		t.Fatalf("expected rung-4 halt, got mode=%d level=%d", h.sess.St.Mode, h.sess.St.DegLevel)
	}
	if h.sess.St.PredPending {
		t.Fatal("rung-4 halt must clear pending forecast")
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	foundHalted, foundDegraded4 := false, false
	for _, rec := range recs {
		if ev, ok := rec.Event.(core.Halted); ok && ev.Reason == core.HaltBudget {
			foundHalted = true
		}
		if ev, ok := rec.Event.(core.Degraded); ok && ev.Level == 4 {
			foundDegraded4 = true
		}
	}
	if !foundHalted {
		t.Fatal("rung-4 halt must log Halted{HaltBudget}")
	}
	if !foundDegraded4 {
		t.Fatal("rung-4 climb must log Degraded{Level:4} in the same group")
	}
}

// An oversized inbox file must halt the runner with caps and move the file to
// quarantine (never silently skip it).
func TestOversizeInboxHaltsRunner(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxBytesPerFile = 4
	if err := os.WriteFile(filepath.Join(h.world, "inbox", "big.txt"), []byte("way too long"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.runner()
	err := r.Tick(h.clk.Now())
	if err == nil {
		t.Fatal("oversize inbox file must halt the runner")
	}
	if h.sess.St.Mode != core.ModeHalt {
		t.Fatalf("expected ModeHalt, got %d", h.sess.St.Mode)
	}
	if _, serr := os.Stat(filepath.Join(h.world, "quarantine", "big.txt")); serr != nil {
		t.Fatalf("oversize file must be quarantined: %v", serr)
	}
	// The sensed halt must be durable and replayable: log carries Halted{HaltCaps}
	// and live state equals fold(log) after the halting batch.
	recs, rerr := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if rerr != nil {
		t.Fatal(rerr)
	}
	foundCaps := false
	all := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		all = append(all, rec.Event)
		if h, ok := rec.Event.(core.Halted); ok && h.Reason == core.HaltCaps {
			foundCaps = true
		}
	}
	if !foundCaps {
		t.Fatal("log must contain Halted{HaltCaps}")
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), all)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatalf("live state differs from replay after sensed halt\n live=%+v\n replay=%+v", h.sess.St, replayed)
	}
}

// Scheduling lag at or beyond a full cadence logs a BudgetTrip and climbs the
// degradation ladder (previously untested).
func TestNoteScheduleLagClimbsLadder(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	if err := r.NoteScheduleLag(1500*time.Millisecond, 500*time.Millisecond, h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if r.DegradeLevel() != 1 {
		t.Fatalf("expected rung 1 after scheduler lag, got %d", r.DegradeLevel())
	}
	if h.sess.St.BudgetTrips != 1 || h.sess.St.DegLevel != 1 {
		t.Fatalf("expected folded BudgetTrip=1 DegLevel=1, got %d/%d", h.sess.St.BudgetTrips, h.sess.St.DegLevel)
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range recs {
		if d, ok := rec.Event.(core.Degraded); ok && d.Reason == "scheduler-lag" {
			found = true
		}
	}
	if !found {
		t.Fatal("scheduler-lag Degraded record not logged")
	}
}

// A lag within the cadence budget must not log a BudgetTrip or climb the ladder.
func TestNoteScheduleLagWithinBudgetIgnored(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	if err := r.NoteScheduleLag(400*time.Millisecond, 500*time.Millisecond, h.clk.Now()); err != nil {
		t.Fatal(err)
	}
	if r.DegradeLevel() != 0 || h.sess.St.BudgetTrips != 0 {
		t.Fatalf("within-budget lag must not trip: level=%d trips=%d", r.DegradeLevel(), h.sess.St.BudgetTrips)
	}
}

// A large backward clock jump (> 1 minute) rebases the shell clock so later
// ticks resume normal dt instead of freezing until wall time catches up.
func TestRunnerBackwardClockRebase(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	base := h.clk.Now()
	if err := r.Tick(base); err != nil {
		t.Fatal(err)
	}
	// Jump forward two minutes, then back 90 seconds (large backward correction).
	if err := r.Tick(base.Add(2 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	back := base.Add(30 * time.Second)
	if err := r.Tick(back); err != nil {
		t.Fatal(err)
	}
	if err := r.Tick(back.Add(500 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	var lastDt int64
	for _, rec := range recs {
		if tk, ok := rec.Event.(core.Tick); ok {
			lastDt = tk.Dt
		}
	}
	if lastDt != int64(500*time.Millisecond) {
		t.Fatalf("expected dt 500ms after rebase, got %dns", lastDt)
	}
}

// A short backward clock jump (<= 1 minute) must also rebase the shell clock so
// later ticks resume normal dt instead of freezing until wall time catches up.
func TestRunnerSmallBackwardClockRebase(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	base := h.clk.Now()
	if err := r.Tick(base); err != nil {
		t.Fatal(err)
	}
	if err := r.Tick(base.Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	back := base.Add(4 * time.Second)
	if err := r.Tick(back); err != nil {
		t.Fatal(err)
	}
	if err := r.Tick(back.Add(500 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	var lastDt int64
	for _, rec := range recs {
		if tk, ok := rec.Event.(core.Tick); ok {
			lastDt = tk.Dt
		}
	}
	if lastDt != int64(500*time.Millisecond) {
		t.Fatalf("expected dt 500ms after a small backward jump rebase, got %dns", lastDt)
	}
}

// A broken inbox halts the runner with the perceive reason (no blind self-journals).
func TestRunnerInvalidInboxHaltsPerceive(t *testing.T) {
	h := newHarness(t)
	if err := os.RemoveAll(filepath.Join(h.world, "inbox")); err != nil {
		t.Fatal(err)
	}
	r := h.runner()
	err := r.Tick(h.clk.Now())
	if err == nil || !strings.Contains(err.Error(), "halted: perceive") {
		t.Fatalf("expected halted: perceive, got %v", err)
	}
	if h.sess.St.Mode != core.ModeHalt {
		t.Fatalf("expected ModeHalt, got %d", h.sess.St.Mode)
	}
}
