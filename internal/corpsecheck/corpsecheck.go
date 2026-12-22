// Package corpsecheck decides, from an action trace, whether a build looks alive.
// It is a pure statistician over (action, mode) sequences and has no I/O, so the
// same code runs in tests and in the `corpse-check` command.
package corpsecheck

import (
	"fmt"
	"math"
	"sort"

	"buddy/internal/core"
)

// Sample is one tick's outcome, as observed from the Session seam.
type Sample struct {
	Action core.Action
	Mode   core.Mode
	TsMs   int64

	// TemplateHash identifies the journal template ("noticed"/"self"/"sleep")
	// and JournalHash the concrete rendered journal content hash (when known,
	// e.g. reconstructed from a log's EffectPlanned record).
	TemplateHash string
	JournalHash  string
}

// Verdict is the liveness result.
type Verdict struct {
	Pass            bool
	ActionCount     int
	Entropy         float64
	DistinctActions int
	MaxActionShare  float64
	JournalPerHour  float64
	IntervalCV      float64
	Autocorr1       float64
	LongestRun      int
	SpectralPeak    float64
	MaxAwakeGapS    float64
	JournalRepeats  int
	NoticeLatencyS  float64
	NoticeCount     int
	Reasons         []string
}

// journalActions are the "meaningful" actions used for liveness (idle excluded).
func isJournal(a core.Action) bool { return a == core.ActionNoticed || a == core.ActionSelf }

// Evaluate computes a liveness verdict over a sample window.
func Evaluate(samples []Sample, windowHours float64) Verdict {
	v := Verdict{Pass: true}
	var actions []core.Action
	var acts []Sample
	for _, s := range samples {
		if isJournal(s.Action) || s.Action == core.ActionSleep {
			actions = append(actions, s.Action)
			acts = append(acts, s)
		}
	}
	v.ActionCount = len(actions)
	// Periodicity/coma statistics are computed even with few actions so tests
	// and diagnostics can see the measured values; gates below require evidence.
	v.Autocorr1, v.SpectralPeak = actionPeriodicity(acts)
	v.LongestRun = longestIdenticalRun(acts)
	v.MaxAwakeGapS = maxAwakeGapS(samples)
	v.JournalRepeats = maxJournalHashRepeats(acts)
	if v.ActionCount == 0 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "no meaningful actions")
		return v
	}
	if !(windowHours > 0) || math.IsNaN(windowHours) || math.IsInf(windowHours, 0) {
		v.Pass = false
		v.Reasons = append(v.Reasons, "indeterminate window (no elapsed time)")
		return v
	}
	if v.ActionCount < 8 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "insufficient evidence (fewer than 8 actions)")
	}

	counts := map[core.Action]int{}
	for _, a := range actions {
		counts[a]++
	}
	v.DistinctActions = len(counts)
	maxShare := 0.0
	for _, c := range counts {
		share := float64(c) / float64(v.ActionCount)
		if share > maxShare {
			maxShare = share
		}
	}
	v.MaxActionShare = maxShare

	// Shannon entropy in bits.
	h := 0.0
	for _, c := range counts {
		p := float64(c) / float64(v.ActionCount)
		h -= p * math.Log2(p)
	}
	v.Entropy = h
	v.JournalPerHour = float64(v.ActionCount) / math.Max(windowHours, 1e-9)
	var cvOK bool
	v.IntervalCV, cvOK = intervalCV(acts)

	// Variety: a zombie does one thing. Two is the honest floor for a real
	// stimulus-poor world (self-journal + sleep); regularity, not the count, is
	// what separates that from a metronome — hence the CV check below.
	if v.DistinctActions < 2 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "fewer than 2 distinct action types (no variety)")
	}
	if maxShare > 0.85 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "one action exceeds 85% of activity")
	}
	if h < 0.8 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "action entropy below 0.8 bits")
	}
	if v.JournalPerHour < 10 || v.JournalPerHour > 60 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "journal actions/hour outside 10..60")
	}
	// Interval variability: a metronome — of any composition — has near-constant
	// gaps (CV ~0). Living timing is irregular. Threshold 0.25: natural scale-1
	// timing measures CV ~0.33-0.38 across seeds, a regular metronome is ~0, and a
	// small-jitter timer metronome (<=15% jitter) stays under 0.1, so 0.25
	// separates them robustly. Wide artificial jitter can approach the natural
	// band, so this gate is paired with diversity, entropy and max-share.
	if len(acts) >= 3 && cvOK && v.IntervalCV < 0.25 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "action intervals too regular (metronome signature)")
	}
	// Periodic-zombie detectors (beyond interval CV): a clockwork rhythm can pass
	// diversity/entropy/CV when diluted by sleep; action-kind autocorrelation,
	// spectral peakiness, and identical-template runs catch it. Evidence needs
	// at least the same 8 actions as the liveness gate.
	if v.ActionCount >= 8 {
		if math.Abs(v.Autocorr1) >= periodicAutocorrLimit {
			v.Pass = false
			v.Reasons = append(v.Reasons, fmt.Sprintf("periodic action sequence (autocorrelation %.2f)", v.Autocorr1))
		}
		if v.SpectralPeak >= periodicPeakinessLimit {
			v.Pass = false
			v.Reasons = append(v.Reasons, fmt.Sprintf("periodic action spectrum (peakiness %.2f)", v.SpectralPeak))
		}
		if v.LongestRun > longestIdenticalRunLimit {
			v.Pass = false
			v.Reasons = append(v.Reasons, fmt.Sprintf("long identical action/template run (%d)", v.LongestRun))
		}
	}
	if v.MaxAwakeGapS > awakeGapLimitS {
		v.Pass = false
		v.Reasons = append(v.Reasons, fmt.Sprintf("awake coma: no meaningful action for %.0fs (5-min rolling window)", v.MaxAwakeGapS))
	}
	if v.JournalRepeats > journalHashRepeatLimit {
		v.Pass = false
		v.Reasons = append(v.Reasons, fmt.Sprintf("journal content_hash repeats %d times", v.JournalRepeats))
	}
	return v
}

// intervalCV is the coefficient of variation (std/mean) of consecutive awake action
// gaps. Gaps originating from a sleep sample/asleep mode (the sleep span) are
// skipped, while the gap into sleep still counts as awake time; duplicate or
// backward timestamps are skipped. With fewer than two positive gaps it returns
// (0, false) so the check does not fire.
func intervalCV(acts []Sample) (float64, bool) {
	if len(acts) < 3 {
		return 0, false
	}
	gaps := make([]float64, 0, len(acts)-1)
	for i := 1; i < len(acts); i++ {
		prev := acts[i-1]
		g := float64(acts[i].TsMs - prev.TsMs)
		if g <= 0 || prev.Action == core.ActionSleep || prev.Mode == core.ModeAsleep {
			continue
		}
		gaps = append(gaps, g)
	}
	if len(gaps) < 2 {
		return 0, false
	}
	mean := 0.0
	for _, g := range gaps {
		mean += g
	}
	mean /= float64(len(gaps))
	if mean == 0 {
		return 0, false
	}
	varsum := 0.0
	for _, g := range gaps {
		d := g - mean
		varsum += d * d
	}
	std := math.Sqrt(varsum / float64(len(gaps)))
	return std / mean, true
}

// Histogram returns counts sorted by action value (for debugging output).
func Histogram(samples []Sample) []int {
	m := map[core.Action]int{}
	for _, s := range samples {
		if isJournal(s.Action) || s.Action == core.ActionSleep {
			m[s.Action]++
		}
	}
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, int(k))
	}
	sort.Ints(keys)
	out := make([]int, len(keys))
	for i, k := range keys {
		out[i] = m[core.Action(k)]
	}
	return out
}
