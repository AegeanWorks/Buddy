// Package selfmodel renders Buddy's self-knowledge from its own state and config.
// It never calls a language model: every line is a deterministic fact drawn from the organism's
// log-folded state, its parameters (which *are* its dispositions), and a forward
// evaluation of its own decision cascade. It knows what it is, what it has done,
// what it is like, and what it will do next — because it can read itself.
package selfmodel

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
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

	LLMEnabled            bool
	LLMRequests           uint64
	LLMCompleted          uint64
	LLMFailed             uint64
	LLMTimeouts           uint64
	LLMIgnored            uint64
	LLMPending            bool
	LLMLastRecommendation string
	LLMLastConfidence     float64
	LLMLastReason         string
	LLMLastModel          string
	LLMActionLoop         bool
	LLMPolicyApplied      uint64
	LLMPolicyRejected     uint64
	LLMPolicyProposal     string
	LLMPolicyAction       string
	LLMPolicyReason       string
	LLMPolicyEffect       string

	PlanActive  bool
	PlanInvalid bool
	PlanID      string
	PlanGoalID  string
	PlanNext    int
	PlanTotal   int
	PlanSteps   []string

	HabitatEnabled    bool
	HabitatInvalid    bool
	HabitatPlace      string
	HabitatHunger     float64
	HabitatCarrying   int
	HabitatGroveYield int
	HabitatMoves      uint64
	HabitatForages    uint64
	HabitatEats       uint64
	HabitatNext       string

	WorldEnabled    bool
	WorldInvalid    bool
	WorldAdapter    string
	WorldSubmitted  uint64
	WorldResults    uint64
	WorldOK         uint64
	WorldFailed     uint64
	WorldPending    int
	WorldQueued     int
	WorldLastResult string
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
	if st.Dead || st.Mode == core.ModeHalt {
		// Terminal/halted states have no next action; Render omits the idle ETA.
		nextAction = "none"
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

		LLMEnabled:    cfg.LLMEnabled,
		LLMActionLoop: cfg.LLMEnabled && cfg.LLMActionLoop,
	}
	if st.LLM != nil {
		f.LLMRequests = st.LLM.Requests
		f.LLMCompleted = st.LLM.Completed
		f.LLMFailed = st.LLM.Failed
		f.LLMTimeouts = st.LLM.Timeouts
		f.LLMIgnored = st.LLM.Ignored
		f.LLMPending = st.LLM.Pending
		f.LLMLastRecommendation = st.LLM.LastRecommendation
		f.LLMLastConfidence = st.LLM.LastConfidence
		f.LLMLastReason = st.LLM.LastReason
		f.LLMLastModel = st.LLM.LastModel
		f.LLMPolicyApplied = st.LLM.PolicyApplied
		f.LLMPolicyRejected = st.LLM.PolicyRejected
		f.LLMPolicyProposal = st.LLM.LastPolicyProposal
		f.LLMPolicyAction = st.LLM.LastPolicyAction
		f.LLMPolicyReason = st.LLM.LastPolicyReason
		f.LLMPolicyEffect = st.LLM.LastPolicyEffect
	}
	if st.Plan != nil {
		f.PlanActive = true
		if !core.ValidPlan(st.Plan) {
			f.PlanInvalid = true
		} else {
			f.PlanID = st.Plan.ID
			f.PlanGoalID = st.Plan.GoalID
			f.PlanNext = st.Plan.Next
			f.PlanTotal = len(st.Plan.Steps)
			f.PlanSteps = append([]string(nil), st.Plan.Steps...)
		}
	}
	if st.Habitat != nil {
		f.HabitatEnabled = true
		if !habitat.Valid(*st.Habitat) {
			f.HabitatInvalid = true
		} else {
			f.HabitatPlace = st.Habitat.Place.String()
			f.HabitatHunger = st.Habitat.Hunger
			f.HabitatCarrying = st.Habitat.Carrying
			f.HabitatGroveYield = st.Habitat.GroveYield
			f.HabitatMoves = st.Habitat.Moves
			f.HabitatForages = st.Habitat.Forages
			f.HabitatEats = st.Habitat.Eats
			f.HabitatNext = habitat.Decide(*st.Habitat).String()
		}
	}
	if cfg.WorldAdapter != "" || st.World != nil {
		f.WorldEnabled = true
		f.WorldAdapter = cfg.WorldAdapter
		if st.World != nil {
			if !core.ValidWorld(st.World) {
				f.WorldInvalid = true
			} else {
				f.WorldSubmitted = st.World.Submitted
				f.WorldResults = st.World.Results
				f.WorldOK = st.World.OK
				f.WorldFailed = st.World.Failed
				f.WorldPending = len(st.World.Pending)
				f.WorldQueued = len(st.World.Queued)
				f.WorldLastResult = st.World.LastResultCode
			}
		}
	}
	return f
}

// Render is the human-readable self-briefing: identity, history, physiology,
// disposition, forecast, integrity.
func Render(f Facts, cfg config.Config) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Buddy %s (%s)\n", selfOneLine(f.OrganismID, 64), selfOneLine(f.SoftIdentity, 64))
	fmt.Fprintf(&b, "  lived: %d ticks (~%s), %d sleeps, %d journals kept, %d novelties ignored\n",
		f.TicksLived, fmtDur(f.LivedSeconds), f.Sleeps, f.Journals, f.IgnoredNovel)
	fmt.Fprintf(&b, "  now:   mode=%s energy_deficit=%.2f curiosity_deficit=%.2f\n", f.Mode, f.Energy, f.Curiosity)
	if f.Stage != "" {
		fmt.Fprintf(&b, "  stage: %s\n", selfOneLine(f.Stage, 80))
	}
	if f.HabitatEnabled {
		if f.HabitatInvalid {
			fmt.Fprintln(&b, "  habitat: invalid")
		} else {
			hunger := "unknown"
			if !math.IsNaN(f.HabitatHunger) && !math.IsInf(f.HabitatHunger, 0) && f.HabitatHunger >= 0 && f.HabitatHunger <= 1 {
				hunger = fmt.Sprintf("%.2f", f.HabitatHunger)
			}
			fmt.Fprintf(&b, "  habitat: place=%s carrying=%d grove_yield=%d hunger=%s forages=%d eats=%d moves=%d next=%s\n",
				selfOneLine(f.HabitatPlace, 16), f.HabitatCarrying, f.HabitatGroveYield, hunger,
				f.HabitatForages, f.HabitatEats, f.HabitatMoves, selfOneLine(f.HabitatNext, 16))
		}
	}
	if f.WorldEnabled {
		if f.WorldInvalid {
			fmt.Fprintln(&b, "  world: invalid")
		} else {
			code := f.WorldLastResult
			if code == "" {
				code = "none"
			}
			adapterName := f.WorldAdapter
			if adapterName == "" {
				adapterName = "unknown"
			}
			fmt.Fprintf(&b, "  world: adapter=%s submitted=%d results=%d ok=%d failed=%d pending=%d queued=%d last_code=%s\n",
				selfOneLine(adapterName, 32), f.WorldSubmitted, f.WorldResults, f.WorldOK, f.WorldFailed,
				f.WorldPending, f.WorldQueued, selfOneLine(code, 32))
		}
	}
	fmt.Fprintf(&b, "  like:  sleeps at energy_deficit>%.2f, notices at salience>=%.2f, time_scale=%.0f\n",
		cfg.EnergySleepAt, f.NoticeThrNow, cfg.TimeScale)
	if f.NextAction == "none" {
		fmt.Fprintf(&b, "  next:  none (%s)\n", selfOneLine(f.NextReason, 120))
	} else {
		fmt.Fprintf(&b, "  next:  %s in %s (%s)\n", selfOneLine(f.NextAction, 40), eta(f.NextETASeconds), selfOneLine(f.NextReason, 120))
	}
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
	if f.LLMEnabled || f.LLMRequests+f.LLMCompleted+f.LLMFailed+f.LLMTimeouts+f.LLMIgnored > 0 {
		fmt.Fprintf(&b, "  think: %d request(s), %d completed, %d failed, %d timeout(s), %d ignored",
			f.LLMRequests, f.LLMCompleted, f.LLMFailed, f.LLMTimeouts, f.LLMIgnored)
		if f.LLMPending {
			fmt.Fprint(&b, "; advice pending")
		} else if f.LLMLastRecommendation != "" {
			conf := "unknown"
			if !math.IsNaN(f.LLMLastConfidence) && !math.IsInf(f.LLMLastConfidence, 0) &&
				f.LLMLastConfidence >= 0 && f.LLMLastConfidence <= 1 {
				conf = fmt.Sprintf("%.2f", f.LLMLastConfidence)
			}
			fmt.Fprintf(&b, "; last advice: %s (%s, %s; model %s)",
				selfOneLine(f.LLMLastRecommendation, 24), conf,
				selfOneLine(f.LLMLastReason, 32), selfOneLine(f.LLMLastModel, 64))
		}
		fmt.Fprintln(&b)
	}
	if f.LLMActionLoop || f.LLMPolicyApplied+f.LLMPolicyRejected > 0 {
		proposal, action, reason := f.LLMPolicyProposal, f.LLMPolicyAction, f.LLMPolicyReason
		if proposal == "" {
			proposal = "none"
		}
		if action == "" {
			action = "none"
		}
		if reason == "" {
			reason = "none"
		}
		effectSuffix := ""
		if f.LLMPolicyEffect != "" {
			effectSuffix = " effect=" + selfOneLine(f.LLMPolicyEffect, 24)
		}
		fmt.Fprintf(&b, "  policy: action_loop=%t applied=%d rejected=%d last=%s->%s (%s%s)\n",
			f.LLMActionLoop, f.LLMPolicyApplied, f.LLMPolicyRejected,
			selfOneLine(proposal, 24), selfOneLine(action, 24), selfOneLine(reason, 24), effectSuffix)
	}
	if f.PlanActive {
		if f.PlanInvalid {
			fmt.Fprintln(&b, "  plan: invalid")
		} else {
			goal := f.PlanGoalID
			if goal == "" {
				goal = "none"
			}
			fmt.Fprintf(&b, "  plan: id=%s goal=%s next=%d/%d steps=%s\n",
				selfOneLine(f.PlanID, 24), selfOneLine(goal, 32), f.PlanNext, f.PlanTotal,
				selfOneLine(strings.Join(f.PlanSteps, ","), 120))
		}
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
			actionName(f.CommitmentAction), selfOneLine(f.CommitmentTarget, 80))
	}
	if f.ActiveEffectID != "" {
		fmt.Fprintf(&b, "  busy:  async effect %s in flight\n", selfOneLine(f.ActiveEffectID, 80))
	}
	if f.OutcomesUnknown > 0 {
		fmt.Fprintf(&b, "  unknown: %d effect outcome(s) unverified\n", f.OutcomesUnknown)
	}
	for _, g := range f.Goals {
		fmt.Fprintf(&b, "  goal:  %s (%s/%s)\n", selfOneLine(g.Text, 80),
			selfOneLine(g.Provenance, 24), selfOneLine(g.Mutability, 24))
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
		fmt.Fprintf(&b, "  memory: %s (%s)\n", selfOneLine(m.Text, 80), selfOneLine(m.Provenance, 24))
	}
	return b.String()
}

func selfOneLine(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r == 0x2028 || r == 0x2029 {
			r = ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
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
	if math.IsNaN(sec) || sec <= 0 {
		return "0s"
	}
	if math.IsInf(sec, 0) || sec >= 1e9 { // unknown / huge would overflow time.Duration
		return "unknown"
	}
	return time.Duration(sec * float64(time.Second)).Round(time.Second).String()
}

func eta(sec float64) string {
	if math.IsNaN(sec) { // NaN
		return "unknown"
	}
	if sec <= 0 {
		return "now"
	}
	if math.IsInf(sec, 0) || sec >= 1e9 {
		return "unknown"
	}
	return time.Duration(sec * float64(time.Second)).Round(time.Second).String()
}
