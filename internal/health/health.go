// Package health turns the folded state and the verified log into the one signal a
// human reads to decide whether Buddy is alive right now — not internal latency
// numbers, but "is it doing meaningful things, and when should it next?".
//
// It is deliberately conservative: STALE and ZOMBIE are diagnoses, not states the
// organism can be in permanently — a halted or stopped process is reported plainly.
package health

import (
	"math"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/store"
)

// Status is the plain liveness verdict.
type Status string

const (
	ALIVE  Status = "ALIVE"
	STALE  Status = "STALE"
	ZOMBIE Status = "ZOMBIE"
	HALTED Status = "HALTED"
	ASLEEP Status = "ASLEEP"
	DEAD   Status = "DEAD"
)

// Report is the full health read-out.
type Report struct {
	Verdict        Status
	Reason         string
	LastActionAgeS float64 // seconds since the last meaningful action or wake (0 if none yet)
	NextExpectedS  float64 // seconds until the next expected meaningful action
	Meaningful     int     // count of meaningful liveness actions in the log (excludes wake)
}

func isMeaningful(kind string) bool {
	switch kind {
	case "EffectDone", "Slept":
		return true
	}
	return false
}

// Assess computes the verdict. nowMs is the wall clock in ms. Meaningful counts
// track the liveness action mix (plan §6b): completed journals (EffectDone OK)
// and sleep transitions (Slept); idle and wake do not increment Meaningful, so a
// process that ticks forever doing nothing reads as ZOMBIE/STALE. Plan §6 still
// treats Wake as an action for status freshness, so a Wake refreshes
// LastActionAgeS for the awake verdict while remaining excluded from the action
// bands and Meaningful count.
func Assess(cfg config.Config, recs []store.Sequenced, st core.State, nowMs int64) Report {
	r := Report{}
	var lastMeaningfulMs int64
	var latestTickMs int64
	hasTick := false
	lastMeaningfulDated := false
	var lastWakeMs int64
	lastWakeDated := false
	for _, rec := range recs {
		// Track the latest tick timestamp so a journal without its own ts still gets
		// a real age (the tick it was produced on).
		if t, ok := rec.Event.(core.Tick); ok && (!hasTick || t.Ts > latestTickMs) {
			latestTickMs = t.Ts
			hasTick = true
		}
		if _, ok := rec.Event.(core.Wake); ok && hasTick {
			lastWakeMs = latestTickMs
			lastWakeDated = true
		}
		meaningful := isMeaningful(rec.Kind)
		if d, ok := rec.Event.(core.EffectDone); ok && !d.OK {
			meaningful = false
		}
		if meaningful {
			r.Meaningful++
			// Only date the action to a tick we actually saw: a meaningful event
			// before any Tick must not read as age 0 (fresh) forever.
			if hasTick {
				lastMeaningfulMs = latestTickMs
				lastMeaningfulDated = true
			} else {
				lastMeaningfulDated = false
			}
		}
	}
	undatedMeaningful := r.Meaningful > 0 && !lastMeaningfulDated
	ageMs := lastMeaningfulMs
	haveAge := lastMeaningfulDated
	if lastWakeDated && (!haveAge || lastWakeMs > ageMs) {
		ageMs = lastWakeMs
		haveAge = true
	}
	if haveAge {
		r.LastActionAgeS = float64(nowMs-ageMs) / 1000.0
		if r.LastActionAgeS < 0 {
			r.LastActionAgeS = 0
		}
	}

	p := core.PredictNext(cfg, st)
	r.NextExpectedS = p.ETASeconds
	if math.IsNaN(r.NextExpectedS) || math.IsInf(r.NextExpectedS, 0) || r.NextExpectedS < 0 {
		r.NextExpectedS = 1e9
	}

	// A sealed organism (Dead) is terminal — not a resume-able halt.
	if st.Dead {
		r.Verdict = DEAD
		r.Reason = "sealed; this organism's life has ended"
		return r
	}
	// A halted organism is reported plainly, never as a zombie.
	if st.Mode == core.ModeHalt {
		r.Verdict = HALTED
		r.Reason = "halted; waiting for resume"
		return r
	}
	if st.Mode == core.ModeAsleep {
		if !hasTick {
			r.Verdict = STALE
			r.Reason = "asleep with no tick timestamp to judge liveness"
			return r
		}
		// A future tick timestamp (clock jumped backward / clock skew) must not be
		// mistaken for fresh sleep: silence would be negative and ASLEEP forever.
		if nowMs+1000 < latestTickMs {
			r.Verdict = STALE
			r.Reason = "clock jumped; tick timestamps are in the future"
			return r
		}
		// A stopped sleeping process freezes the folded mode; compare wall silence
		// against the predicted wake ETA so a corpse does not read ASLEEP forever.
		silenceS := float64(nowMs-latestTickMs) / 1000.0
		eta := r.NextExpectedS
		if math.IsNaN(eta) || math.IsInf(eta, 0) || eta < 0 || eta >= 1e9 {
			eta = 0
		}
		limit := 2*eta + 300
		if silenceS > limit {
			r.Verdict = ZOMBIE
			r.Reason = "stopped while asleep (silent past wake ETA)"
			return r
		}
		r.Verdict = ASLEEP
		r.Reason = "resting; will wake when energy recovers"
		return r
	}
	// A timestamp in the future (forward wall-clock jump) must not read as fresh.
	// A 1s tolerance absorbs NTP/scheduling jitter without hiding a real jump.
	if hasTick && nowMs+1000 < latestTickMs {
		r.Verdict = STALE
		r.Reason = "clock jumped; tick timestamps are in the future"
		return r
	}
	if undatedMeaningful {
		r.Verdict = STALE
		r.Reason = "meaningful action has no tick timestamp"
		return r
	}

	// Awake: compare the silence against the idle window that should have fired.
	// Use the organism's actual frozen episode window when set (it is jittered
	// per episode), falling back to the configured maximum.
	window := st.IdleWindowS
	if math.IsNaN(window) || math.IsInf(window, 0) || window <= 0 {
		window = float64(cfg.IdleAfterMaxS)
	}
	elapsedS := st.IdleSeconds
	// A stopped process freezes the folded idle counter, so prefer wall-clock
	// silence since the last recorded tick when the log has one.
	if hasTick && nowMs > latestTickMs {
		if wall := float64(nowMs-latestTickMs) / 1000.0; wall > elapsedS {
			elapsedS = wall
		}
	}
	if r.Meaningful == 0 {
		if elapsedS <= window {
			r.Verdict = ALIVE
			r.Reason = "young; first action still pending"
			return r
		}
		if elapsedS <= 2*window {
			r.Verdict = STALE
			r.Reason = "no meaningful action yet"
			return r
		}
		r.Verdict = ZOMBIE
		r.Reason = "no meaningful action well past the idle window"
		return r
	}
	if r.LastActionAgeS > 2*window {
		r.Verdict = ZOMBIE
		r.Reason = "silent past twice the idle window"
		return r
	}
	if r.LastActionAgeS > window {
		r.Verdict = STALE
		r.Reason = "silent past the idle window"
		return r
	}
	r.Verdict = ALIVE
	r.Reason = "recently active"
	return r
}

// HumanDuration renders seconds compactly.
func HumanDuration(s float64) string {
	if math.IsNaN(s) || s <= 0 {
		return "now"
	}
	if math.IsInf(s, 0) || s >= 1e9 {
		return "unknown"
	}
	return time.Duration(s * float64(time.Second)).Round(time.Second).String()
}
