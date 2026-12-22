package core_test

import (
	"sort"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

// BenchmarkReduceIdleTick measures the pure reducer on an idle tick (the hot
// compute path budgeted at median < 1 ms by plan §4).
func BenchmarkReduceIdleTick(b *testing.B) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "bench"
	st.Curiosity.Deficit = 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i), Dt: 0}})
	}
}

// BenchmarkReduceHabitatTick measures the full quiet habitat tick: Reduce
// advances the body and emits its action, then the emitted fold applies it.
func BenchmarkReduceHabitatTick(b *testing.B) {
	cfg := config.Default()
	cfg.HabitatEnabled = true
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "bench-hab", SoftIdentity: "curious"}})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		next, em, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i), Dt: int64(500 * time.Millisecond)}})
		if len(em) > 0 {
			st, _, _ = core.Reduce(cfg, next, em)
		} else {
			st = next
		}
	}
}

func TestReduceTickMedianBudget(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "median"
	st.Curiosity.Deficit = 0
	const n = 1000
	durs := make([]time.Duration, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i), Dt: 0}})
		durs[i] = time.Since(start)
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	median := durs[n/2]
	if median > time.Millisecond {
		t.Fatalf("idle tick compute median %s exceeds 1 ms budget", median)
	}
	t.Logf("idle Reduce median %s p99 %s over %d ticks", median, durs[n*99/100], n)
}

// Soak gate: one full virtual day (172,800 ticks at 500 ms) through the pure
// reducer with emitted events and journal effects folded; state stays bounded
// and the pass stays well inside the perf gate.
func TestSoak24hVirtualDay(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "soak-24h"
	start := time.Now()
	var emitted, em []core.Event
	var reqs []core.EffectRequested
	for i := 0; i < 172800; i++ {
		tick := core.Tick{Ts: int64(i) * 500, Dt: int64(500 * time.Millisecond)}
		st, emitted, reqs = core.Reduce(cfg, st, []core.Event{tick})
		if len(emitted) > 0 {
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
		for _, r := range reqs {
			done := core.EffectDone{ID: r.ID, OK: true, Hash: "h" + r.ID}
			st, em, _ = core.Reduce(cfg, st, []core.Event{done})
			if len(em) > 0 {
				st, _, _ = core.Reduce(cfg, st, em)
			}
		}
	}
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("24h virtual soak took %s (> 2 s gate)", elapsed)
	}
	if len(st.Seen) > cfg.SeenLRUCap || len(st.JournalRefs) > 3 || len(st.AppliedIDs) > 256 {
		t.Fatalf("state collections unbounded after 24h: seen=%d refs=%d applied=%d",
			len(st.Seen), len(st.JournalRefs), len(st.AppliedIDs))
	}
	t.Logf("24h virtual soak (172800 ticks): %s, ticks=%d journals=%d sleeps=%d",
		elapsed, st.TickCount, st.JournalCount, st.SleepCount)
}
