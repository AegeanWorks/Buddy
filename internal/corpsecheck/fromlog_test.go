package corpsecheck_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/corpsecheck"
	"buddy/internal/run"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/store"
)

// FromLog must reconstruct action samples from a real event log: journals from
// EffectRequested (kind), sleeps from Slept, and a duration from Tick timestamps.
func TestFromLogReconstructsActions(t *testing.T) {
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Genesis", Event: core.Genesis{OrganismID: "x"}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1000}},
		{Seq: 3, Kind: "EffectRequested", Event: core.EffectRequested{ID: "e1", Type: "write-journal", KindName: "noticed"}},
		{Seq: 4, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: true}},
		{Seq: 5, Kind: "Tick", Event: core.Tick{Ts: 4000}},
		{Seq: 6, Kind: "Slept", Event: core.Slept{Energy: 0.9}},
		{Seq: 7, Kind: "Tick", Event: core.Tick{Ts: 7000}},
		{Seq: 8, Kind: "EffectRequested", Event: core.EffectRequested{ID: "e2", Type: "write-journal", KindName: "self"}},
		{Seq: 9, Kind: "EffectDone", Event: core.EffectDone{ID: "e2", OK: true}},
		{Seq: 10, Kind: "Tick", Event: core.Tick{Ts: 10_000}},
	}
	samples, dur := corpsecheck.FromLog(recs)
	actions := filterActions(samples)
	if len(actions) != 3 {
		t.Fatalf("expected 3 actions (noticed+sleep+self), got %d", len(actions))
	}
	if actions[0].Action != core.ActionNoticed {
		t.Errorf("sample 0 = %v, want noticed", actions[0].Action)
	}
	if actions[1].Action != core.ActionSleep {
		t.Errorf("sample 1 = %v, want sleep", actions[1].Action)
	}
	if actions[2].Action != core.ActionSelf {
		t.Errorf("sample 2 = %v, want self", actions[2].Action)
	}
	if want := 9.0; dur != want { // (10000-1000)/1000
		t.Errorf("duration = %.1fs, want %.1fs", dur, want)
	}
}

// A real lived trace, evaluated from its own log, must read as ALIVE — the whole
// point of -log mode. This drives the real runner so the log is genuine.
func TestRealLogGateOnLivedTrace(t *testing.T) {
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
		if err := s.AppendGroup([]core.Event{core.Genesis{OrganismID: "lived"}}, nil, true); err != nil {
			t.Fatal(err)
		}
	}
	state, _, _ := core.Reduce(cfg, core.NewState(), evs)
	sess := session.New(cfg, state)
	clk := clock.NewFake(time.Unix(1700000000, 0))
	r := run.New(cfg, sess, s, world, clk)
	for i := 0; i < 4000; i++ {
		if err := r.Tick(clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		clk.Advance(500 * time.Millisecond)
	}
	s.Close()

	recs, err := store.ReadSequenced(stPath)
	if err != nil {
		t.Fatal(err)
	}
	samples, durS := corpsecheck.FromLog(recs)
	v := corpsecheck.Evaluate(samples, durS/3600.0)
	t.Logf("real-log: actions=%d ent=%.2f distinct=%d max=%.2f /h=%.1f reasons=%v",
		v.ActionCount, v.Entropy, v.DistinctActions, v.MaxActionShare, v.JournalPerHour, v.Reasons)
	if !v.Pass {
		t.Fatalf("a real lived trace should read ALIVE, got reasons=%v", v.Reasons)
	}
}

// Uncompleted or failed effects must not count as life: a log full of failed
// journal requests must not be certified ALIVE.
func TestFromLogIgnoresFailedAndUnresolvedEffects(t *testing.T) {
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Tick", Event: core.Tick{Ts: 1000}},
		{Seq: 2, Kind: "EffectRequested", Event: core.EffectRequested{ID: "e1", Type: "write-journal", KindName: "noticed"}},
		{Seq: 3, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: false, Reason: "disk"}},
		{Seq: 4, Kind: "EffectRequested", Event: core.EffectRequested{ID: "e2", Type: "write-journal", KindName: "self"}},
		{Seq: 5, Kind: "Tick", Event: core.Tick{Ts: 60_000}},
	}
	samples, _ := corpsecheck.FromLog(recs)
	if actions := filterActions(samples); len(actions) != 0 {
		t.Fatalf("failed/unresolved effects must not produce action samples, got %+v", actions)
	}
}

// A perfectly regular self+sleep alternation has 2 action types (which now passes
// the variety check) but must be rejected by the interval-CV check — proving the
// gate has teeth against a two-type metronome, not just against dead/journal-only.
func TestRegularTwoTypeMetronomeRejected(t *testing.T) {
	var samples []corpsecheck.Sample
	// 30 actions, alternating self/sleep every exactly 60s, over 0.5h.
	for i := 0; i < 30; i++ {
		a := core.ActionSelf
		if i%2 == 1 {
			a = core.ActionSleep
		}
		samples = append(samples, corpsecheck.Sample{Action: a, TsMs: int64(i) * 60_000})
	}
	v := corpsecheck.Evaluate(samples, 0.5)
	t.Logf("regular two-type: pass=%v distinct=%d ent=%.2f cv=%.3f reasons=%v",
		v.Pass, v.DistinctActions, v.Entropy, v.IntervalCV, v.Reasons)
	if v.DistinctActions < 2 {
		t.Fatalf("expected 2 distinct types, got %d", v.DistinctActions)
	}
	if v.Pass {
		t.Fatalf("a perfectly regular two-type sequence must be rejected as a metronome")
	}
	if v.IntervalCV >= 0.25 {
		t.Fatalf("expected CV ~0 for regular gaps, got %.3f", v.IntervalCV)
	}
}

// An unknown/foreign journal kind must not arm a pending action or count as life.
func TestFromLogIgnoresUnknownKind(t *testing.T) {
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Tick", Event: core.Tick{Ts: 1000}},
		{Seq: 2, Kind: "EffectRequested", Event: core.EffectRequested{ID: "u1", Type: "write-journal", KindName: "mystery"}},
		{Seq: 3, Kind: "EffectDone", Event: core.EffectDone{ID: "u1", OK: true}},
		{Seq: 4, Kind: "Tick", Event: core.Tick{Ts: 2000}},
	}
	samples, _ := corpsecheck.FromLog(recs)
	if actions := filterActions(samples); len(actions) != 0 {
		t.Fatalf("unknown KindName must not count as life, got %+v", actions)
	}
}

// A failed done settles the pending ID: a later duplicate OK done for the same
// id must not retroactively count the failed action as life.
func TestFromLogFailedDoneSettlesPending(t *testing.T) {
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Tick", Event: core.Tick{Ts: 1000}},
		{Seq: 2, Kind: "EffectRequested", Event: core.EffectRequested{ID: "e1", Type: "write-journal", KindName: "noticed"}},
		{Seq: 3, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: false, Reason: "disk"}},
		{Seq: 4, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: true}},
	}
	samples, _ := corpsecheck.FromLog(recs)
	if actions := filterActions(samples); len(actions) != 0 {
		t.Fatalf("failed done must settle pending, got %+v", actions)
	}
}

func TestFromLogIgnoresEmptyNovelHash(t *testing.T) {
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.Perceived{Hash: "", IsNovel: true}),
		rec(3, core.Tick{Ts: 200_000}),
	}
	_, _, stats := corpsecheck.FromLogWithStats(recs)
	if stats.NoticeCount != 0 || stats.NoticeLatencyMaxS != 0 {
		t.Fatalf("empty novel hash must not count as a stimulus: %+v", stats)
	}
}

func TestFromLogHaltResumeResetsAwakeGap(t *testing.T) {
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.EffectRequested{ID: "e1", Type: "write-journal", KindName: "self"}),
		rec(3, core.EffectDone{ID: "e1", OK: true, Hash: "j1"}),
		rec(4, core.Halted{Reason: core.HaltVeto}),
		rec(5, core.Resume{Cause: core.CauseOperator}),
		rec(6, core.Tick{Ts: 200_000}),
		rec(7, core.EffectRequested{ID: "e2", Type: "write-journal", KindName: "self"}),
		rec(8, core.EffectDone{ID: "e2", OK: true, Hash: "j2"}),
	}
	v, _ := corpsecheck.EvaluateLog(recs)
	if v.MaxAwakeGapS != 0 {
		t.Fatalf("halt span must not count as awake gap, got %.0fs", v.MaxAwakeGapS)
	}
}

// Actions logged before the first Tick cannot be timestamped: they are skipped
// rather than stamped with TsMs=0 (which would skew interval CV).
func TestFromLogSkipsLeadingActions(t *testing.T) {
	recs := []store.Sequenced{
		{Seq: 1, Kind: "Slept", Event: core.Slept{Energy: 0.9}},
		{Seq: 2, Kind: "Tick", Event: core.Tick{Ts: 1000}},
		{Seq: 3, Kind: "EffectRequested", Event: core.EffectRequested{ID: "e1", Type: "write-journal", KindName: "noticed"}},
		{Seq: 4, Kind: "EffectDone", Event: core.EffectDone{ID: "e1", OK: true}},
	}
	samples, dur := corpsecheck.FromLog(recs)
	actions := filterActions(samples)
	if len(actions) != 1 || actions[0].TsMs != 1000 {
		t.Fatalf("expected one timestamped action sample, got %+v (all=%+v)", actions, samples)
	}
	if dur != 0 {
		t.Fatalf("single tick span should be 0, got %v", dur)
	}
}
