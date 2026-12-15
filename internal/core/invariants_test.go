package core_test

import (
	"math"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

// Grid: extreme dt and deficits at every boundary must clamp and never produce
// NaN/Inf.
func TestGridNoNaNInf(t *testing.T) {
	cfg := config.Default()
	dts := []int64{0, 1, int64(3600 * 1e9), int64(24 * 3600 * 1e9)}
	deficits := []float64{0, 0.2, 0.5, 0.8, 0.999999, 1}
	for _, dt := range dts {
		for _, d := range deficits {
			st := core.NewState()
			st.OrganismID = "g"
			st.Energy.Deficit = d
			st.Curiosity.Deficit = d
			out, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: dt}})
			if math.IsNaN(out.Energy.Deficit) || math.IsInf(out.Energy.Deficit, 0) ||
				math.IsNaN(out.Curiosity.Deficit) || math.IsInf(out.Curiosity.Deficit, 0) {
				t.Fatalf("NaN/Inf at dt=%d d=%v", dt, d)
			}
			if out.Energy.Deficit < 0 || out.Energy.Deficit > 1 {
				t.Fatalf("energy out of bounds: %v", out.Energy.Deficit)
			}
			if out.Curiosity.Deficit < 0 || out.Curiosity.Deficit > 1 {
				t.Fatalf("curiosity out of bounds: %v", out.Curiosity.Deficit)
			}
		}
	}
}

// Composition cell 1: a novel item arriving on the same tick the energy crosses
// the sleep threshold. Invariants: no panic, coherent state, sleep wins the mode
// but the notice is not lost (it stays pending until awake).
func TestCompositionNovelPlusSleep(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "c"
	st.Energy.Deficit = 0.79 // one big tick pushes over 0.8
	out, _, _ := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: "inbox", Hash: "h", Size: 5, IsNovel: true},
		core.Tick{Ts: 1, Dt: int64(60 * 1e9)},
	})
	if out.Mode != core.ModeAsleep {
		t.Fatalf("expected asleep, got %v", out.Mode)
	}
	if out.PendingNotice != "h" {
		t.Fatalf("pending notice lost on sleep: %q", out.PendingNotice)
	}
}

// Composition cell 2: dt=0 must be a no-op for drives (no negative accrual).
func TestCompositionZeroDt(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "c"
	st.Energy.Deficit = 0.3
	out, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: 0}})
	if out.Energy.Deficit != 0.3 {
		t.Fatalf("dt=0 changed energy: %v", out.Energy.Deficit)
	}
}

// Composition cell 3: a huge forward jump is capped (DtCap) and logged.
func TestCompositionHugeDtCapped(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "c"
	out, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(24 * 3600 * 1e3), Dt: int64(24 * 3600 * 1e9)}})
	if len(emitted) == 0 {
		t.Fatal("huge dt should emit ClockJump")
	}
	if _, ok := emitted[0].(core.ClockJump); !ok {
		t.Fatalf("expected ClockJump, got %T", emitted[0])
	}
	out, _, _ = core.Reduce(cfg, out, emitted)
	if out.ClockJumpCount == 0 {
		t.Fatal("ClockJump not counted after fold")
	}
}

// Composition cell 4: clock jumps backward (negative dt) is clamped to 0.
func TestCompositionNegativeDt(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "c"
	st.Energy.Deficit = 0.4
	out, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 0, Dt: -int64(10 * 1e9)}})
	if out.Energy.Deficit < 0.4 {
		t.Fatalf("negative dt decreased energy: %v", out.Energy.Deficit)
	}
}

// Soak: 10k ticks keep state bounded and produce a coherent fold.
func TestSoakBounded(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "soak"
	for i := 0; i < 10000; i++ {
		var emitted []core.Event
		var reqs []core.EffectRequested
		st, emitted, reqs = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i) * 500, Dt: int64(500 * 1e6)}})
		if len(emitted) > 0 {
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
		for _, r := range reqs {
			done := core.EffectDone{ID: r.ID, OK: true, Hash: "h" + r.ID}
			st, _, _ = core.Reduce(cfg, st, []core.Event{done})
		}
	}
	if len(st.Seen) > cfg.SeenLRUCap {
		t.Fatalf("seen map unbounded: %d > %d", len(st.Seen), cfg.SeenLRUCap)
	}
	if len(st.JournalRefs) > 3 {
		t.Fatalf("journal refs unbounded: %d > 3", len(st.JournalRefs))
	}
	if math.IsNaN(st.Energy.Deficit) || math.IsNaN(st.Curiosity.Deficit) {
		t.Fatal("NaN after soak")
	}
}

// A novel item below the salience threshold is IGNORED: it emits NovelIgnored and
// must NOT be recorded as LastNoticed (earlier it overwrote LastNoticed with a
// hash that was never noticed, so a later journal could name the wrong item).
func TestIgnoredNovelDoesNotSetLastNoticed(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "ln"
	// curiosity 0 and energy at its setpoint -> mismatch 0 -> salience 0 < thr.
	st.Energy.Deficit = 0.2
	st.Curiosity.Deficit = 0.0
	out, emitted, _ := core.Reduce(cfg, st, []core.Event{core.Perceived{Hash: "ignored-hash", IsNovel: true}})
	sawIgnored := false
	for _, e := range emitted {
		if _, ok := e.(core.NovelIgnored); ok {
			sawIgnored = true
		}
	}
	if !sawIgnored {
		t.Fatalf("expected NovelIgnored for a below-threshold item, emitted=%v", emitted)
	}
	if out.LastNoticed == "ignored-hash" {
		t.Fatalf("LastNoticed was set by an ignored item")
	}

	// With curiosity high the same kind of item IS noticed and sets LastNoticed.
	st2 := core.NewState()
	st2.OrganismID = "ln"
	st2.Curiosity.Deficit = 1.0
	out2, _, _ := core.Reduce(cfg, st2, []core.Event{core.Perceived{Hash: "noticed-hash", IsNovel: true}})
	if out2.LastNoticed != "noticed-hash" {
		t.Fatalf("expected LastNoticed=noticed-hash, got %q", out2.LastNoticed)
	}
}
