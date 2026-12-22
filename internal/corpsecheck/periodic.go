package corpsecheck

import (
	"crypto/sha256"
	"encoding/hex"
	"math"

	"buddy/internal/core"
)

// Periodicity/coma thresholds, calibrated against the live arms, five seeds,
// scale-1 runs, and the real-log trace (see LAB Run 31): living traces measured
// |autocorr1| <= 0.63, spectral peakiness <= 0.68 (quiet two-type real trace),
// longest identical run <= 4 and max awake gap <= 219s; clockwork rhythms
// approach autocorr 1 or peakiness 1, and an identical-template spam builds a
// long run. The peakiness limit sits above the quiet two-type live trace, whose
// natural self/sleep alternation is not a zombie signature.
const (
	periodicAutocorrLimit    = 0.75
	periodicPeakinessLimit   = 0.85
	longestIdenticalRunLimit = 8
	awakeGapLimitS           = 300.0 // 5-minute rolling window / 2*idleAfterMinS
	journalHashRepeatLimit   = 2     // identical journal content_hash may appear >2 times -> fail
	noticeLatencyLimitS      = 120.0 // minutes-late noticing is zombie behaviour
)

// templateHash gives a short deterministic identifier for a journal template.
func templateHash(template string) string {
	if template == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(template))
	return hex.EncodeToString(sum[:8])
}

func actionKindName(a core.Action) string {
	switch a {
	case core.ActionNoticed:
		return "noticed"
	case core.ActionSelf:
		return "self"
	case core.ActionSleep:
		return "sleep"
	default:
		return "idle"
	}
}

func sampleTemplate(s Sample) string {
	if s.TemplateHash != "" {
		return s.TemplateHash
	}
	return templateHash(actionKindName(s.Action))
}

// actionPeriodicity returns the lag-1 autocorrelation and the spectral
// peakiness of the meaningful action-kind sequence (numeric action IDs).
func actionPeriodicity(acts []Sample) (autocorr, peakiness float64) {
	if len(acts) < 3 {
		return 0, 0
	}
	xs := make([]float64, len(acts))
	for i, s := range acts {
		xs[i] = float64(s.Action)
	}
	return lag1Autocorr(xs), spectralPeakiness(xs)
}

// lag1Autocorr is Pearson's lag-1 autocorrelation of xs. A degenerate series
// (zero variance) has no lag correlation and returns 0.
func lag1Autocorr(xs []float64) float64 {
	n := len(xs)
	if n < 3 {
		return 0
	}
	mean := 0.0
	for _, x := range xs {
		mean += x
	}
	mean /= float64(n)
	varNum, varDen := 0.0, 0.0
	for i := 0; i < n; i++ {
		d := xs[i] - mean
		varDen += d * d
		if i+1 < n {
			varNum += d * (xs[i+1] - mean)
		}
	}
	if varDen == 0 {
		return 0
	}
	return varNum / varDen
}

// spectralPeakiness is the fraction of non-DC periodogram power concentrated in
// the strongest one-sided frequency bin: a pure periodic pattern approaches 1,
// irregular living timing spreads its power across bins. Zero-variance series
// have no non-DC power and return 0.
func spectralPeakiness(xs []float64) float64 {
	n := len(xs)
	if n < 4 {
		return 0
	}
	mean := 0.0
	for _, x := range xs {
		mean += x
	}
	mean /= float64(n)
	demeaned := make([]float64, n)
	for i, x := range xs {
		demeaned[i] = x - mean
	}
	var total, maxPower float64
	for k := 1; k <= n/2; k++ {
		var re, im float64
		for i, x := range demeaned {
			ang := -2 * math.Pi * float64(k*i) / float64(n)
			re += x * math.Cos(ang)
			im += x * math.Sin(ang)
		}
		p := re*re + im*im
		// One-sided spectrum: interior frequencies appear twice (k and n-k).
		if !(n%2 == 0 && k == n/2) {
			p *= 2
		}
		total += p
		if p > maxPower {
			maxPower = p
		}
	}
	if total == 0 {
		return 0
	}
	return maxPower / total
}

// longestIdenticalRun is the longest consecutive run of the same
// (action, template_hash) in the meaningful-action sequence.
func longestIdenticalRun(acts []Sample) int {
	best, cur := 0, 0
	var prevAction core.Action
	var prevTemplate string
	for _, s := range acts {
		tmpl := sampleTemplate(s)
		if cur > 0 && s.Action == prevAction && tmpl == prevTemplate {
			cur++
		} else {
			cur = 1
			prevAction = s.Action
			prevTemplate = tmpl
		}
		if cur > best {
			best = cur
		}
	}
	return best
}

// maxAwakeGapS is the largest gap between meaningful actions while Awake,
// excluding sleep spans. It consumes the full sample stream (idle ticks and
// awake markers included) so the awake clock restarts at wake, not at the prior
// sleep action.
func maxAwakeGapS(samples []Sample) float64 {
	maxGap := 0.0
	lastMeaningful := int64(0)
	haveLast := false
	awakening := false
	for _, s := range samples {
		if s.Mode == core.ModeAsleep || s.Mode == core.ModeHalt {
			// Measure the awake gap accrued into the boundary before excluding
			// the sleep/halt span that follows.
			if haveLast && s.TsMs > lastMeaningful {
				if gap := float64(s.TsMs-lastMeaningful) / 1000.0; gap > maxGap {
					maxGap = gap
				}
			}
			awakening = true
			haveLast = false
			lastMeaningful = 0
			continue
		}
		meaningful := isJournal(s.Action) || s.Action == core.ActionSleep
		if awakening {
			lastMeaningful = s.TsMs
			haveLast = true
			awakening = false
			if meaningful {
				continue
			}
		}
		if haveLast && s.TsMs > lastMeaningful {
			if gap := float64(s.TsMs-lastMeaningful) / 1000.0; gap > maxGap {
				maxGap = gap
			}
		}
		if meaningful {
			lastMeaningful = s.TsMs
			haveLast = true
		} else if !haveLast {
			lastMeaningful = s.TsMs
			haveLast = true
		}
	}
	return maxGap
}

// maxJournalHashRepeats is the largest occurrence count of any concrete journal
// content hash (0 when no journal hashes are known).
func maxJournalHashRepeats(acts []Sample) int {
	counts := map[string]int{}
	best := 0
	for _, s := range acts {
		if s.JournalHash == "" {
			continue
		}
		counts[s.JournalHash]++
		if counts[s.JournalHash] > best {
			best = counts[s.JournalHash]
		}
	}
	return best
}
