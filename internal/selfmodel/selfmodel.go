// Package selfmodel renders Buddy's self-knowledge from its own state and config.
// No language model: every line is a deterministic fact drawn from the organism's
// log-folded state, its parameters (which *are* its dispositions), and a forward
// evaluation of its own decision cascade. It knows what it is, what it has done,
// what it is like, and what it will do next — because it can read itself.
package selfmodel

import (
	"fmt"
	"strings"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

// Facts is a structured self-record (also what a briefing carries).
type Facts struct {
	OrganismID     string
	SoftIdentity   string
	Mode           string
	Energy         float64
	Curiosity      float64
	TicksLived     uint64
	LivedSeconds   float64
	Sleeps         uint64
	Journals       uint64
	Dead           bool
	IgnoredNovel   uint64
	PredHits       uint64
	PredMisses     uint64
	TunedCount     uint64
	LogTruncations uint64
	NoticeThrNow   float64
	Briefings      uint64
	ResumeNotes    uint64
	ChainSeq       uint64
	NextAction     string
	NextETASeconds float64
	NextReason     string
	Alive          bool
	DegLevel       uint8
	BudgetTrips    uint64

	CommitmentsKept   uint64
	CommitmentsBroken uint64
	CommitmentActive  bool
	CommitmentAction  core.Action
	CommitmentTarget  string

	ActiveEffectID  string
	EffectsStarted  uint64
	OutcomesUnknown uint64

	Goals []core.Goal

	Dreams        uint64
	LastDreamRefs []core.Ref

	Stage string

	Peers          []core.Peer
	SocialReceived uint64
	SocialSent     uint64

	Memories []core.Memory
}

// Describe folds state + config into a self-record. chainSeq is the current log
// length (supplied by the shell; selfmodel itself is pure).
func Describe(cfg config.Config, st core.State, chainSeq uint64) Facts {
	p := core.PredictNext(cfg, st)
	mode := modeName(st.Mode)
	if st.Dead {
		mode = "sealed"
	}
	nextAction := actionName(p.Action)
	if st.Mode == core.ModeAsleep && p.Action == core.ActionSleep {
		// Asleep: the next meaningful event is the wake, not another sleep.
		nextAction = "wake"
	}
	f := Facts{
		OrganismID:     st.OrganismID,
		SoftIdentity:   st.SoftIdentity,
		Mode:           mode,
		Energy:         st.Energy.Deficit,
		Curiosity:      st.Curiosity.Deficit,
		TicksLived:     st.TickCount,
		LivedSeconds:   st.LivedSeconds,
		Sleeps:         st.SleepCount,
		Journals:       st.JournalCount,
		Dead:           st.Dead,
		IgnoredNovel:   st.NovelIgnoredCount,
		PredHits:       st.PredHits,
		PredMisses:     st.PredMisses,
		TunedCount:     st.TunedCount,
		LogTruncations: st.LogTruncations,
		NoticeThrNow:   core.EffectiveNoticeThr(cfg, st),
		Briefings:      st.Briefings,
		ResumeNotes:    st.ResumeNotes,
		ChainSeq:       chainSeq,
		NextAction:     nextAction,
		NextETASeconds: p.ETASeconds,
		NextReason:     p.Reason,
		Alive:          st.Mode != core.ModeHalt && !st.Dead,
		DegLevel:       st.DegLevel,
		BudgetTrips:    st.BudgetTrips,

		CommitmentsKept:   st.CommitmentsKept,
		CommitmentsBroken: st.CommitmentsBroken,
		CommitmentActive:  st.CommitmentActive,
		CommitmentAction:  st.CommitmentAction,
		CommitmentTarget:  st.CommitmentTarget,

		ActiveEffectID:  st.ActiveEffectID,
		EffectsStarted:  st.EffectsStarted,
		OutcomesUnknown: st.OutcomesUnknown,

		Goals: append([]core.Goal(nil), st.Goals...),

		Dreams:        st.Dreams,
		LastDreamRefs: append([]core.Ref(nil), st.LastDreamRefs...),

		Stage: st.Stage,

		Peers:          append([]core.Peer(nil), st.Peers...),
		SocialReceived: st.SocialReceived,
		SocialSent:     st.SocialSent,

		Memories: append([]core.Memory(nil), st.Memories...),
	}
	return f
}

// Render is the human-readable self-briefing: identity, history, physiology,
// disposition, forecast, integrity.
func Render(f Facts, cfg config.Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Buddy %s (%s)\n", f.OrganismID, f.SoftIdentity)
	fmt.Fprintf(&b, "  lived: %d ticks (~%s), %d sleeps, %d journals kept, %d novelties ignored\n",
		f.TicksLived, fmtDur(f.LivedSeconds), f.Sleeps, f.Journals, f.IgnoredNovel)
	fmt.Fprintf(&b, "  now:   mode=%s energy_deficit=%.2f curiosity_deficit=%.2f\n", f.Mode, f.Energy, f.Curiosity)
	if f.Stage != "" {
		fmt.Fprintf(&b, "  stage: %s\n", f.Stage)
	}
	fmt.Fprintf(&b, "  like:  sleeps at energy_deficit>%.2f, notices at salience>=%.2f, time_scale=%.0f\n",
		cfg.EnergySleepAt, f.NoticeThrNow, cfg.TimeScale)
	fmt.Fprintf(&b, "  next:  %s in %s (%s)\n", f.NextAction, eta(f.NextETASeconds), f.NextReason)
	state := "ALIVE"
	if f.Dead {
		state = "SEALED"
	} else if !f.Alive {
		state = "HALTED"
	}
	fmt.Fprintf(&b, "  self:  %s, log chain length %d\n", state, f.ChainSeq)
	if f.DegLevel > 0 {
		fmt.Fprintf(&b, "  deg:   level %d (%d budget trips)\n", f.DegLevel, f.BudgetTrips)
	}
	if f.LogTruncations > 0 {
		fmt.Fprintf(&b, "  scar:  survived %d log tear(s) - a torn tail was cut and the chain resumed\n", f.LogTruncations)
	}
	if total := f.PredHits + f.PredMisses; total > 0 {
		acc := 100.0 * float64(f.PredHits) / float64(total)
		fmt.Fprintf(&b, "  know:  predicted my own next action %d/%d correctly (%.0f%%)\n", f.PredHits, total, acc)
	}
	if f.TunedCount > 0 {
		fmt.Fprintf(&b, "  tuned: notice_thr %.2f (default %.2f) after %d adjustment(s)\n",
			f.NoticeThrNow, cfg.NoticeThr, f.TunedCount)
	}
	if total := f.CommitmentsKept + f.CommitmentsBroken; total > 0 {
		fmt.Fprintf(&b, "  word:  kept %d/%d commitments (broke %d)\n",
			f.CommitmentsKept, total, f.CommitmentsBroken)
	}
	if f.CommitmentActive {
		fmt.Fprintf(&b, "  intent: committed to %s (%s)\n",
			actionName(f.CommitmentAction), f.CommitmentTarget)
	}
	if f.ActiveEffectID != "" {
		fmt.Fprintf(&b, "  busy:  async effect %s in flight\n", f.ActiveEffectID)
	}
	if f.OutcomesUnknown > 0 {
		fmt.Fprintf(&b, "  unknown: %d effect outcome(s) unverified\n", f.OutcomesUnknown)
	}
	for _, g := range f.Goals {
		fmt.Fprintf(&b, "  goal:  %s (%s/%s)\n", selfOneLine(g.Text, 80), g.Provenance, g.Mutability)
	}
	if f.Dreams > 0 {
		fmt.Fprintf(&b, "  dream: %d dream episode(s) while asleep; last recombined %d memory ref(s)\n",
			f.Dreams, len(f.LastDreamRefs))
	}
	if len(f.Peers) > 0 || f.SocialReceived > 0 || f.SocialSent > 0 {
		fmt.Fprintf(&b, "  social: %d peer(s), received %d, sent %d\n",
			len(f.Peers), f.SocialReceived, f.SocialSent)
	}
	for _, m := range f.Memories {
		fmt.Fprintf(&b, "  memory: %s (%s)\n", selfOneLine(m.Text, 80), m.Provenance)
	}
	return b.String()
}

func selfOneLine(s string, max int) string {
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			r = ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			continue
		}
		if n >= max {
			b.WriteString("...")
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func modeName(m core.Mode) string {
	switch m {
	case core.ModeAwake:
		return "awake"
	case core.ModeAsleep:
		return "asleep"
	case core.ModeHalt:
		return "halted"
	default:
		return "?"
	}
}

func actionName(a core.Action) string {
	switch a {
	case core.ActionIdle:
		return "idle"
	case core.ActionNoticed:
		return "journal-noticed"
	case core.ActionSelf:
		return "journal-self"
	case core.ActionSleep:
		return "sleep"
	default:
		return "?"
	}
}

func fmtDur(sec float64) string {
	if sec <= 0 {
		return "0s"
	}
	if sec >= 1e9 || sec != sec { // unknown / NaN would overflow time.Duration
		return "unknown"
	}
	return (time.Duration(sec) * time.Second).Round(time.Second).String()
}

func eta(sec float64) string {
	if sec != sec { // NaN
		return "unknown"
	}
	if sec <= 0 {
		return "now"
	}
	if sec >= 1e9 {
		return "unknown"
	}
	return (time.Duration(sec) * time.Second).Round(time.Second).String()
}
