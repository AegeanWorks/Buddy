package corpsecheck_test

import (
	"fmt"
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/corpsecheck"
	"buddy/internal/shell/store"
)

func hasReason(v corpsecheck.Verdict, substr string) bool {
	return strings.Contains(strings.Join(v.Reasons, "; "), substr)
}

// A self,self,sleep rhythm with irregular timing clears diversity, entropy,
// max-share and interval-CV, but the action-kind spectrum still identifies the
// clockwork pattern (peakiness ~1).
func TestPeriodicSpectrumRejectsDilutedRhythmBeyondCV(t *testing.T) {
	gaps := []int64{60_000, 240_000, 90_000, 180_000, 45_000, 210_000, 75_000, 150_000}
	var samples []corpsecheck.Sample
	ts := int64(0)
	for i := 0; i < 24; i++ {
		act := core.ActionSelf
		if i%3 == 2 {
			act = core.ActionSleep
		}
		if i > 0 {
			ts += gaps[(i-1)%len(gaps)]
		}
		samples = append(samples, corpsecheck.Sample{Action: act, Mode: core.ModeAwake, TsMs: ts})
	}
	v := corpsecheck.Evaluate(samples, float64(ts)/3_600_000.0)
	t.Logf("diluted rhythm: pass=%v cv=%.2f ac=%.2f peak=%.2f reasons=%v",
		v.Pass, v.IntervalCV, v.Autocorr1, v.SpectralPeak, v.Reasons)
	if v.Pass {
		t.Fatal("diluted periodic rhythm must be rejected")
	}
	if v.IntervalCV < 0.25 {
		t.Fatalf("fixture should clear the CV gate, got CV=%.3f", v.IntervalCV)
	}
	if !hasReason(v, "periodic action spectrum") {
		t.Fatalf("expected spectral-periodicity reason, got %v", v.Reasons)
	}
}

// Alternating action kinds with irregular gaps clear the CV gate but have a
// strong lag-1 autocorrelation and must be rejected.
func TestAutocorrRejectsAlternatingKinds(t *testing.T) {
	gaps := []int64{30_000, 180_000, 50_000, 120_000, 40_000, 150_000}
	var samples []corpsecheck.Sample
	ts := int64(0)
	for i := 0; i < 30; i++ {
		act := core.ActionSelf
		if i%2 == 1 {
			act = core.ActionSleep
		}
		if i > 0 {
			ts += gaps[(i-1)%len(gaps)]
		}
		samples = append(samples, corpsecheck.Sample{Action: act, Mode: core.ModeAwake, TsMs: ts})
	}
	v := corpsecheck.Evaluate(samples, float64(ts)/3_600_000.0)
	t.Logf("alternating: pass=%v cv=%.2f ac=%.2f peak=%.2f reasons=%v",
		v.Pass, v.IntervalCV, v.Autocorr1, v.SpectralPeak, v.Reasons)
	if v.Pass {
		t.Fatal("alternating action kinds must be rejected")
	}
	if v.IntervalCV < 0.25 {
		t.Fatalf("fixture should clear the CV gate, got CV=%.3f", v.IntervalCV)
	}
	if !hasReason(v, "periodic action sequence") {
		t.Fatalf("expected autocorrelation reason, got %v", v.Reasons)
	}
}

// A run of identical (action, template) beyond the limit is rejected even for
// a single action kind.
func TestLongIdenticalTemplateRunRejected(t *testing.T) {
	var samples []corpsecheck.Sample
	for i := 0; i < 20; i++ {
		samples = append(samples, corpsecheck.Sample{
			Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: int64(i) * 30_000,
		})
	}
	v := corpsecheck.Evaluate(samples, 0.25)
	if v.Pass || !hasReason(v, "long identical action/template run") {
		t.Fatalf("expected long-run rejection, got pass=%v reasons=%v", v.Pass, v.Reasons)
	}
}

// A long awake gap with no meaningful action fails the rolling liveness window
// even if hourly action-rate bands look healthy.
func TestAwakeComaGapRejected(t *testing.T) {
	var samples []corpsecheck.Sample
	for i := 0; i < 10; i++ {
		samples = append(samples, corpsecheck.Sample{
			Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: int64(i) * 20_000,
		})
	}
	comaAt := int64(180_000) + 360_000
	samples = append(samples, corpsecheck.Sample{Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: comaAt})
	for i := 1; i <= 10; i++ {
		samples = append(samples, corpsecheck.Sample{
			Action: core.ActionSelf, Mode: core.ModeAwake, TsMs: comaAt + int64(i)*20_000,
		})
	}
	v := corpsecheck.Evaluate(samples, 0.25)
	if v.Pass || !hasReason(v, "awake coma") {
		t.Fatalf("expected awake-coma rejection, got pass=%v gap=%.0f reasons=%v", v.Pass, v.MaxAwakeGapS, v.Reasons)
	}
	if v.MaxAwakeGapS != 360 {
		t.Fatalf("MaxAwakeGapS = %.0f, want 360", v.MaxAwakeGapS)
	}
}

// Identical journal content hashes repeating past the threshold are rejected.
func TestJournalHashRepeatsRejected(t *testing.T) {
	var samples []corpsecheck.Sample
	for i := 0; i < 12; i++ {
		h := fmt.Sprintf("jh-%d", i)
		if i < 3 {
			h = "same"
		}
		samples = append(samples, corpsecheck.Sample{
			Action: core.ActionNoticed, Mode: core.ModeAwake, TsMs: int64(i) * 60_000, JournalHash: h,
		})
	}
	v := corpsecheck.Evaluate(samples, 0.25)
	if v.JournalRepeats != 3 {
		t.Fatalf("JournalRepeats = %d, want 3", v.JournalRepeats)
	}
	if v.Pass || !hasReason(v, "journal content_hash repeats 3 times") {
		t.Fatalf("expected repeat rejection, got pass=%v reasons=%v", v.Pass, v.Reasons)
	}
}

func rec(seq int, ev core.Event) store.Sequenced {
	return store.Sequenced{Seq: uint64(seq), Kind: ev.Kind(), Event: ev}
}

// Same-tick notice has zero stimulus latency; a late notice (>120s) and a never
// resolved novel hash both trip the latency gate in EvaluateLog.
func TestFromLogNoticeLatencyGate(t *testing.T) {
	// Same-tick: Perceived logged before its Tick, noticed in that tick.
	same := []store.Sequenced{
		rec(1, core.Tick{Ts: 1000}),
		rec(2, core.Perceived{Hash: "h1", IsNovel: true}),
		rec(3, core.Tick{Ts: 1000}),
		rec(4, core.EffectRequested{ID: "e1", Type: "write-journal", KindName: "noticed"}),
		rec(5, core.EffectPlanned{ID: "e1", Type: "write-journal", Path: "p", ContentHash: "content-1"}),
		rec(6, core.EffectDone{ID: "e1", OK: true, Path: "p", Hash: "content-1"}),
	}
	samples, _, stats := corpsecheck.FromLogWithStats(same)
	if stats.NoticeCount != 1 || stats.NoticeLatencyMaxS != 0 {
		t.Fatalf("same-tick stats: count=%d max=%.2fs, want count=1 max=0", stats.NoticeCount, stats.NoticeLatencyMaxS)
	}
	if len(samples) != 1 || samples[0].JournalHash != "content-1" || samples[0].TemplateHash == "" {
		t.Fatalf("sample did not carry journal/template hash: %+v", samples)
	}
	if v, _ := corpsecheck.EvaluateLog(same); hasReason(v, "inbox notice latency") {
		t.Fatalf("same-tick notice must not trip latency: %v", v.Reasons)
	}

	// Late notice: first seen at t=1s (next tick), noticed 180s later.
	late := []store.Sequenced{
		rec(1, core.Tick{Ts: 0}),
		rec(2, core.Perceived{Hash: "late", IsNovel: true}),
		rec(3, core.Tick{Ts: 1000}),
		rec(4, core.Tick{Ts: 181_000}),
		rec(5, core.EffectRequested{ID: "e2", Type: "write-journal", KindName: "noticed"}),
		rec(6, core.EffectPlanned{ID: "e2", Type: "write-journal", Path: "p2", ContentHash: "content-2"}),
		rec(7, core.EffectDone{ID: "e2", OK: true, Path: "p2", Hash: "content-2"}),
	}
	_, _, stats = corpsecheck.FromLogWithStats(late)
	if stats.NoticeCount != 1 || stats.NoticeLatencyMaxS != 180 {
		t.Fatalf("late stats: count=%d max=%.1fs, want count=1 max=180", stats.NoticeCount, stats.NoticeLatencyMaxS)
	}
	v, _ := corpsecheck.EvaluateLog(late)
	if v.Pass || !hasReason(v, "inbox notice latency") {
		t.Fatalf("late notice must trip latency gate: pass=%v reasons=%v", v.Pass, v.Reasons)
	}

	// Never resolved: stimulus seen at t=1s, trace ends 199s later.
	never := []store.Sequenced{
		rec(1, core.Tick{Ts: 0}),
		rec(2, core.Perceived{Hash: "never", IsNovel: true}),
		rec(3, core.Tick{Ts: 1000}),
		rec(4, core.Tick{Ts: 200_000}),
	}
	_, _, stats = corpsecheck.FromLogWithStats(never)
	if stats.NoticeCount != 1 || stats.NoticeLatencyMaxS != 199 {
		t.Fatalf("never-noticed stats: count=%d max=%.1fs, want count=1 max=199", stats.NoticeCount, stats.NoticeLatencyMaxS)
	}
	v, _ = corpsecheck.EvaluateLog(never)
	if !hasReason(v, "inbox notice latency") {
		t.Fatalf("never-noticed stimulus must trip latency gate: %v", v.Reasons)
	}
}

// A wake marker restarts the awake clock after sleep so an awake coma after
// waking is still measured from the wake, not from the prior sleep action.
func TestFromLogWakeMarkerMeasuresAwakeComa(t *testing.T) {
	recs := []store.Sequenced{
		rec(1, core.Tick{Ts: 0}),
		rec(2, core.EffectRequested{ID: "e1", Type: "write-journal", KindName: "self"}),
		rec(3, core.EffectDone{ID: "e1", OK: true, Path: "p", Hash: "j1"}),
		rec(4, core.Slept{Energy: 0.9}),
		rec(5, core.Tick{Ts: 1000}),
		rec(6, core.Wake{Cause: core.CauseScheduled}),
		rec(7, core.Tick{Ts: 401_000}),
		rec(8, core.EffectRequested{ID: "e2", Type: "write-journal", KindName: "self"}),
		rec(9, core.EffectDone{ID: "e2", OK: true, Path: "p", Hash: "j2"}),
	}
	samples, durS := corpsecheck.FromLog(recs)
	foundWakeMarker := false
	for _, s := range samples {
		if s.Action == core.ActionIdle && s.Mode == core.ModeAwake {
			foundWakeMarker = true
		}
	}
	if !foundWakeMarker {
		t.Fatal("expected an idle awake marker for the Wake event")
	}
	v := corpsecheck.Evaluate(samples, durS/3600.0)
	if v.MaxAwakeGapS < 399 {
		t.Fatalf("awake gap from wake should be ~400s, got %.0f", v.MaxAwakeGapS)
	}
	if !hasReason(v, "awake coma") {
		t.Fatalf("awake coma after wake must be rejected, got %v", v.Reasons)
	}
}
