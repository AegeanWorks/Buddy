package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

// runFlood drives the real reducer like the live loop: a novel item every
// novelEvery ticks, emitted events folded back (as the shell does). Returns the
// folded state and any ParamTuned events emitted.
func runFlood(t *testing.T, cfg config.Config, ticks, novelEvery int) (core.State, []core.ParamTuned) {
	t.Helper()
	st := core.NewState()
	st.OrganismID = "tune-test"
	var tuned []core.ParamTuned
	for i := 0; i < ticks; i++ {
		evs := []core.Event{}
		if novelEvery > 0 && i%novelEvery == 0 {
			evs = append(evs, core.Perceived{Source: "inbox", Hash: "h" + itoaCore(i), Size: 10, IsNovel: true})
		}
		evs = append(evs, core.Tick{Ts: int64(i) * 500, Dt: int64(500e6)})
		var emitted []core.Event
		var reqs []core.EffectRequested
		st, emitted, reqs = core.Reduce(cfg, st, evs)
		for _, e := range emitted {
			if pt, ok := e.(core.ParamTuned); ok {
				tuned = append(tuned, pt)
			}
		}
		if len(emitted) > 0 {
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
		for _, r := range reqs {
			done := core.EffectDone{ID: r.ID, OK: true, Hash: "h" + r.ID}
			st, _, _ = core.Reduce(cfg, st, []core.Event{done})
		}
	}
	return st, tuned
}

func itoaCore(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}

// At high stimulus (tempo above the healthy band) the organism learns to be more
// selective: noticeThr rises and a ParamTuned event is logged with a reason.
func TestSelfTuningRaisesThresholdAtHighTempo(t *testing.T) {
	cfg := config.Default()
	cfg.TuneWindowS = 600
	st, tuned := runFlood(t, cfg, 20000, 10)
	if st.TunedCount == 0 || len(tuned) == 0 {
		t.Fatalf("expected tuning at high tempo, got tunedCount=%d events=%d", st.TunedCount, len(tuned))
	}
	if st.NoticeThr <= cfg.NoticeThr {
		t.Fatalf("expected noticeThr to rise from %.2f, got %.2f", cfg.NoticeThr, st.NoticeThr)
	}
	if tuned[0].Param != "notice_thr" || tuned[0].Reason != "tempo-high" {
		t.Fatalf("unexpected ParamTuned: %+v", tuned[0])
	}
}

// A normal (non-flood) cadence is inside the band, so it does not tune: the
// learned parameter stays the default and behaviour is unchanged.
func TestSelfTuningStaysQuietWhenTempoHealthy(t *testing.T) {
	cfg := config.Default()
	st, tuned := runFlood(t, cfg, 20000, 900)
	if st.TunedCount != 0 || len(tuned) != 0 {
		t.Fatalf("healthy tempo should not tune: count=%d events=%d thr=%.2f", st.TunedCount, len(tuned), st.NoticeThr)
	}
}

// The organism can tune itself only within the operator's bounds: it cannot widen
// its own sensitivity past NoticeThrMax (P8: cannot widen its own governance).
func TestSelfTuningRespectsBounds(t *testing.T) {
	cfg := config.Default()
	cfg.TuneWindowS = 1 // tune constantly
	cfg.TuneLR = 10     // huge step
	cfg.TuneHighPerH = 0
	cfg.TuneLowPerH = 0
	cfg.NoticeThrMax = 0.7
	st, _ := runFlood(t, cfg, 4000, 10)
	if st.NoticeThr > cfg.NoticeThrMax {
		t.Fatalf("noticeThr %.2f exceeded operator max %.2f", st.NoticeThr, cfg.NoticeThrMax)
	}
	if st.NoticeThr != cfg.NoticeThrMax {
		t.Fatalf("expected clamp to max %.2f, got %.2f", cfg.NoticeThrMax, st.NoticeThr)
	}
}

// Low tempo lowers the threshold (become more attentive), also clamped to min.
func TestSelfTuningLowersThresholdAtLowTempo(t *testing.T) {
	cfg := config.Default()
	cfg.TuneWindowS = 1
	cfg.TuneLR = 10
	cfg.TuneLowPerH = 1e6
	cfg.NoticeThrMin = 0.3
	st, _ := runFlood(t, cfg, 4000, 0) // no stimuli: tempo low
	if st.NoticeThr != cfg.NoticeThrMin {
		t.Fatalf("expected clamp to min %.2f, got %.2f", cfg.NoticeThrMin, st.NoticeThr)
	}
}

// Tuning is part of the fold: replaying the same full event stream reproduces
// the same learned threshold and tuning count.
func TestSelfTuningReplayEquality(t *testing.T) {
	cfg := config.Default()
	cfg.TuneWindowS = 600

	// Drive incrementally, recording every event in order (inputs + emitted).
	st := core.NewState()
	genesis := core.Genesis{OrganismID: "tune-test"}
	st, _, _ = core.Reduce(cfg, st, []core.Event{genesis})
	var all []core.Event
	all = append(all, genesis)
	tuned := 0
	for i := 0; i < 20000; i++ {
		evs := []core.Event{}
		if i%10 == 0 {
			evs = append(evs, core.Perceived{Source: "inbox", Hash: "h" + itoaCore(i), Size: 10, IsNovel: true})
		}
		evs = append(evs, core.Tick{Ts: int64(i) * 500, Dt: int64(500e6)})
		var emitted []core.Event
		var reqs []core.EffectRequested
		st, emitted, reqs = core.Reduce(cfg, st, evs)
		all = append(all, evs...)
		all = append(all, emitted...)
		for _, e := range emitted {
			if _, ok := e.(core.ParamTuned); ok {
				tuned++
			}
		}
		if len(emitted) > 0 {
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
		for _, r := range reqs {
			done := core.EffectDone{ID: r.ID, OK: true, Hash: "h" + r.ID}
			st, _, _ = core.Reduce(cfg, st, []core.Event{done})
			all = append(all, done)
		}
	}
	if tuned == 0 {
		t.Fatal("no tuning occurred: self-tuning regression (test data should trigger ParamTuned)")
	}
	// Replay the whole log in one batch from a fresh state.
	replayed, _, _ := core.Reduce(cfg, core.NewState(), all)
	if replayed.NoticeThr != st.NoticeThr {
		t.Fatalf("replay diverged: NoticeThr incr=%.4f replay=%.4f", st.NoticeThr, replayed.NoticeThr)
	}
	if replayed.TunedCount != st.TunedCount {
		t.Fatalf("replay diverged: TunedCount incr=%d replay=%d", st.TunedCount, replayed.TunedCount)
	}
}
