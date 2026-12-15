package run_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/run"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/store"
)

type harness struct {
	root  string
	world string
	cfg   config.Config
	store *store.Store
	sess  *session.Session
	clk   *clock.Fake
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	root := t.TempDir()
	world := filepath.Join(root, "world")
	for _, d := range []string{"inbox", "notes", "journal", "quarantine"} {
		if err := os.MkdirAll(filepath.Join(world, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	stPath := filepath.Join(root, "state", "events.log")
	s, evs, err := store.Open(stPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		g := core.Genesis{OrganismID: "buddy-test", SoftIdentity: "curious"}
		if err := s.AppendGroup([]core.Event{g}, nil, true); err != nil {
			t.Fatal(err)
		}
		evs = []core.Event{g}
	}
	state, _, _ := core.Reduce(cfg, core.NewState(), evs)
	sess := session.New(cfg, state)
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	t.Cleanup(func() { s.Close() })
	return &harness{root: root, world: world, cfg: cfg, store: s, sess: sess, clk: clk}
}

func (h *harness) runner() *run.Runner { return run.New(h.cfg, h.sess, h.store, h.world, h.clk) }

func TestGoldenHappyWake(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.world, "inbox", "hello.txt"), []byte("a new thing"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.runner()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	h.clk.Advance(500 * time.Millisecond)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 2: %v", err)
	}
	entries, _ := os.ReadDir(filepath.Join(h.world, "journal"))
	if len(entries) == 0 {
		t.Fatal("expected a journal entry for the noticed item")
	}
	b, _ := os.ReadFile(filepath.Join(h.world, "journal", entries[0].Name()))
	t.Logf("journal: %s", string(b))
	if len(b) == 0 {
		t.Fatal("journal entry empty")
	}
}

func TestGoldenSelfInitiation(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	for i := 0; i < 700; i++ { // > max idle window (220s at 0.5s ticks)
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	entries, _ := os.ReadDir(filepath.Join(h.world, "journal"))
	if len(entries) == 0 {
		t.Fatal("expected a self-initiated journal after idle")
	}
}

func TestGoldenTireAndWake(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	sawSleep := false
	for i := 0; i < 20000; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		if h.sess.St.Mode == core.ModeAsleep {
			sawSleep = true
		}
		if sawSleep && h.sess.St.Mode == core.ModeAwake {
			return
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	t.Fatalf("never completed sleep->wake cycle (mode=%d, energy=%.2f)", h.sess.St.Mode, h.sess.St.Energy.Deficit)
}

// In a calm world (no external surprises) a deterministic organism should know
// its own next action almost always. This is a regression guard: an earlier bug
// armed a forecast on the same tick a journal fired, which the following
// EffectDone orphaned, producing spurious prediction timeouts (accuracy ~60%).
func TestCalmWorldSelfPredictionIsAccurate(t *testing.T) {
	h := newHarness(t)
	r := h.runner()
	for i := 0; i < 4000; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	total := h.sess.St.PredHits + h.sess.St.PredMisses
	if total < 10 {
		t.Fatalf("too few predictions resolved (%d) to judge accuracy", total)
	}
	acc := 100.0 * float64(h.sess.St.PredHits) / float64(total)
	t.Logf("calm-world self-prediction: %d/%d = %.0f%%", h.sess.St.PredHits, total, acc)
	if acc < 90 {
		t.Fatalf("calm-world self-prediction too low: %.0f%% (regression in forecast arming?)", acc)
	}
}
