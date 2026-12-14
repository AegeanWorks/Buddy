// Package corpsecheck decides, from an action trace, whether a build looks alive.
// It is a pure statistician over (action, mode) sequences and has no I/O, so the
// same code runs in tests and in the `corpse-check` command.
package corpsecheck

import (
	"math"
	"sort"

	"buddy/internal/core"
)

// Sample is one tick's outcome, as observed from the Session seam.
type Sample struct {
	Action core.Action
	Mode   core.Mode
	TsMs   int64
}

// Verdict is the liveness result.
type Verdict struct {
	Pass            bool
	ActionCount     int
	Entropy         float64
	DistinctActions int
	MaxActionShare  float64
	JournalPerHour  float64
	Reasons         []string
}

// journalActions are the "meaningful" actions used for liveness (idle excluded).
func isJournal(a core.Action) bool { return a == core.ActionNoticed || a == core.ActionSelf }

// Evaluate computes a liveness verdict over a sample window.
func Evaluate(samples []Sample, windowHours float64) Verdict {
	v := Verdict{Pass: true}
	var actions []core.Action
	for _, s := range samples {
		if isJournal(s.Action) || s.Action == core.ActionSleep {
			actions = append(actions, s.Action)
		}
	}
	v.ActionCount = len(actions)
	if v.ActionCount == 0 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "no meaningful actions")
		return v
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

	if v.DistinctActions < 3 {
		v.Pass = false
		v.Reasons = append(v.Reasons, "fewer than 3 distinct action types")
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
	return v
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
