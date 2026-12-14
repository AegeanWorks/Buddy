package health_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/health"
	"buddy/internal/shell/store"
)

func rec(seq uint64, e core.Event) store.Sequenced {
	return store.Sequenced{Seq: seq, Kind: e.Kind(), Event: e}
}

func TestAsleepIsAsleep(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeAsleep
	r := health.Assess(cfg, []store.Sequenced{rec(1, core.Tick{Ts: 1000})}, st, 1000)
	if r.Verdict != health.ASLEEP {
		t.Fatalf("expected ASLEEP, got %s", r.Verdict)
	}
}

func TestHaltedIsHalted(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Mode = core.ModeHalt
	r := health.Assess(cfg, nil, st, 1000)
	if r.Verdict != health.HALTED {
		t.Fatalf("expected HALTED, got %s", r.Verdict)
	}
}

func TestRecentJournalIsAlive(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectDone{ID: "e", OK: true}),
		rec(3, core.Tick{Ts: 2000}),
	}
	// now only 10s after the last meaningful tick (2s)
	r := health.Assess(cfg, recs, st, 12_000)
	if r.Verdict != health.ALIVE {
		t.Fatalf("expected ALIVE, got %s (%s) age=%.1f", r.Verdict, r.Reason, r.LastActionAgeS)
	}
	if r.Meaningful != 1 {
		t.Fatalf("expected 1 meaningful, got %d", r.Meaningful)
	}
}

func TestLongSilenceIsZombie(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	// last meaningful at tick ts=1000 (1s); now hours later
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectDone{ID: "e", OK: true}),
	}
	now := int64(1000 + 10_000_000) // +10,000s
	r := health.Assess(cfg, recs, st, now)
	if r.Verdict != health.ZOMBIE {
		t.Fatalf("expected ZOMBIE, got %s (%s) age=%.1f", r.Verdict, r.Reason, r.LastActionAgeS)
	}
}

func TestNoActionsMidwayIsStale(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	// 1.5 windows elapsed (window=maxS seconds; ticks are 0.5s)
	st.TickCount = uint64((cfg.IdleAfterMaxS * 3) / 2 * 2)
	r := health.Assess(cfg, nil, st, 1000)
	if r.Verdict != health.STALE {
		t.Fatalf("expected STALE, got %s (%s)", r.Verdict, r.Reason)
	}
}
