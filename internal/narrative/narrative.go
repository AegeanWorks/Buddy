// Package narrative builds a citation-backed story of Buddy from its own log.
// Every claim carries the event seq positions it is derived from — prose is a
// VIEW over the log, never an authority that can drift from it. No language
// model call: the wording is templated, the facts and their citations are exact.
package narrative

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/shell/store"
)

// Claim is one sentence of self-narrative plus the log positions that back it.
type Claim struct {
	Text  string
	Cites []uint64
}

// Narrative is the ordered set of claims.
type Narrative struct {
	Claims []Claim
}

// Uncited returns claims with no citation — there must be none (a claim that
// cannot point at the log is an assertion, not knowledge).
func (n Narrative) Uncited() []Claim {
	var out []Claim
	for _, c := range n.Claims {
		if len(c.Cites) == 0 {
			out = append(out, c)
		}
	}
	return out
}

// Build derives the narrative from verified records and the folded state.
func Build(cfg config.Config, recs []store.Sequenced, st core.State) Narrative {
	var n Narrative
	add := func(text string, cites ...uint64) {
		n.Claims = append(n.Claims, Claim{Text: text, Cites: cites})
	}

	// Identity — from the genesis record. Claims are only emitted with a real
	// citation: a claim that cannot point at the log is an assertion, not knowledge.
	var genesisSeq uint64
	var haveGenesis bool
	for _, r := range recs {
		if g, ok := r.Event.(core.Genesis); ok {
			genesisSeq = r.Seq
			haveGenesis = true
			add(fmt.Sprintf("I am %s (%s), and my beginning is recorded at seq %d.",
				oneLine(g.OrganismID, 64), oneLine(g.SoftIdentity, 64), r.Seq), r.Seq)
			break
		}
	}
	// anchor is a real seq to cite for constitution/state claims (genesis when
	// present, else the first record; no anchor -> those claims are omitted).
	anchor := genesisSeq
	if !haveGenesis && len(recs) > 0 {
		anchor = recs[0].Seq
	}
	if anchor > 0 {
		// The notice threshold is constitution (Genesis) until self-tuning changes
		// it; then the claim cites the ParamTuned record that set it, not Genesis.
		cites := anchor
		if st.ThrLearned {
			for _, r := range recs {
				if pt, ok := r.Event.(core.ParamTuned); ok && pt.Param == "notice_thr" {
					cites = r.Seq
				}
			}
		}
		add(fmt.Sprintf("I am made to sleep when energy passes %.2f and to notice when salience reaches %.2f.", cfg.EnergySleepAt, core.EffectiveNoticeThr(cfg, st)), cites)
	}

	// History — folded facts, citing the records that produced them.
	var journalSeqs, sleepSeqs, wakeSeqs, ignoredSeqs, tunedSeqs, truncSeqs []uint64
	var commitSeqs, keptSeqs, brokenSeqs, unknownOutSeqs, goalSeqs, dreamSeqs []uint64
	var socialInSeqs, socialOutSeqs, memorySeqs []uint64
	var thinkReqSeqs, thinkDoneSeqs, thinkFailedSeqs, thinkTimeoutSeqs []uint64
	var habitatSeqs []uint64
	var worldReqSeqs, worldResultSeqs []uint64
	var policySeqs []uint64
	// Mirror the reducer's per-ID idempotency (AppliedIDs, capped at 256) so the
	// "most recent entry" citation never points at a duplicate/unapplied record.
	const appliedJournalCap = 256
	appliedJournal := map[string]bool{}
	var appliedOrder []string
	for _, r := range recs {
		switch r.Event.(type) {
		case core.EffectDone:
			// Mirror the reducer exactly: every non-empty EffectDone ID is marked
			// applied (even a failed one), empty IDs are never dedupe keys, and only
			// an applied OK record counts a journal.
			d := r.Event.(core.EffectDone)
			if d.ID == "" || !appliedJournal[d.ID] {
				if d.ID != "" {
					appliedJournal[d.ID] = true
					appliedOrder = append(appliedOrder, d.ID)
					if len(appliedOrder) > appliedJournalCap {
						delete(appliedJournal, appliedOrder[0])
						appliedOrder = appliedOrder[1:]
					}
				}
				if d.OK {
					switch d.Type {
					case "write-message":
						socialOutSeqs = append(socialOutSeqs, r.Seq)
					case core.WorldEffectRequest:
						worldReqSeqs = append(worldReqSeqs, r.Seq)
					default:
						journalSeqs = append(journalSeqs, r.Seq)
					}
				}
			}
		case core.Slept:
			sleepSeqs = append(sleepSeqs, r.Seq)
		case core.Wake:
			wakeSeqs = append(wakeSeqs, r.Seq)
		case core.NovelIgnored:
			ignoredSeqs = append(ignoredSeqs, r.Seq)
		case core.ParamTuned:
			tunedSeqs = append(tunedSeqs, r.Seq)
		case core.LogTruncated:
			truncSeqs = append(truncSeqs, r.Seq)
		case core.Committed:
			commitSeqs = append(commitSeqs, r.Seq)
		case core.CommitmentKept:
			keptSeqs = append(keptSeqs, r.Seq)
		case core.CommitmentBroken:
			brokenSeqs = append(brokenSeqs, r.Seq)
		case core.OutcomeUnknown:
			unknownOutSeqs = append(unknownOutSeqs, r.Seq)
		case core.GoalSet, core.GoalRetired:
			goalSeqs = append(goalSeqs, r.Seq)
		case core.Remembered, core.Forgotten:
			memorySeqs = append(memorySeqs, r.Seq)
		case core.Dreamed:
			dreamSeqs = append(dreamSeqs, r.Seq)
		case core.Perceived:
			if r.Event.(core.Perceived).Source == "social" {
				socialInSeqs = append(socialInSeqs, r.Seq)
			}
		case core.ThinkRequested:
			thinkReqSeqs = append(thinkReqSeqs, r.Seq)
		case core.ThinkCompleted:
			thinkDoneSeqs = append(thinkDoneSeqs, r.Seq)
		case core.ThinkFailed:
			thinkFailedSeqs = append(thinkFailedSeqs, r.Seq)
		case core.ThinkTimedOut:
			thinkTimeoutSeqs = append(thinkTimeoutSeqs, r.Seq)
		case core.HabitatAction:
			habitatSeqs = append(habitatSeqs, r.Seq)
		case core.WorldResult:
			worldResultSeqs = append(worldResultSeqs, r.Seq)
		case core.PolicyDecision:
			policySeqs = append(policySeqs, r.Seq)
		}
	}

	if len(journalSeqs) > 0 {
		latest := journalSeqs[len(journalSeqs)-1]
		// Folded total is authoritative when present; a fresh State built only from
		// the records falls back to the deduped applied-journal count.
		count := st.JournalCount
		if count == 0 {
			count = uint64(len(journalSeqs))
		}
		add(fmt.Sprintf("I have journalled %d time(s); my most recent entry is logged at seq %d.", count, latest), latest)
	} else if anchor > 0 && st.JournalCount == 0 {
		add("I have not journalled anything yet.", anchor)
	}
	// Sleeps and wakes use the same retained-record window so pruning cannot
	// produce a mixed cumulative/window count in one sentence.
	if len(sleepSeqs) > 0 {
		add(fmt.Sprintf("I have slept %d time(s) and woken %d time(s); my last sleep is logged at seq %d.",
			len(sleepSeqs), len(wakeSeqs), sleepSeqs[len(sleepSeqs)-1]), sleepSeqs[len(sleepSeqs)-1])
	}
	if len(ignoredSeqs) > 0 {
		count := st.NovelIgnoredCount
		if count == 0 {
			count = uint64(len(ignoredSeqs))
		}
		add(fmt.Sprintf("I have let %d novelty(ies) pass unrecorded.", count), ignoredSeqs...)
	}
	if len(tunedSeqs) > 0 {
		thr := core.EffectiveNoticeThr(cfg, st)
		count := st.TunedCount
		if count == 0 {
			count = uint64(len(tunedSeqs))
		}
		add(fmt.Sprintf("I have retuned my own sensitivity %d time(s); I now notice at salience>=%.2f (last change at seq %d).",
			count, thr, tunedSeqs[len(tunedSeqs)-1]), tunedSeqs[len(tunedSeqs)-1])
	}
	if len(truncSeqs) > 0 {
		add(fmt.Sprintf("A torn tail of my log was cut %d time(s) and the chain resumed; the last cut is logged at seq %d.",
			len(truncSeqs), truncSeqs[len(truncSeqs)-1]), truncSeqs[len(truncSeqs)-1])
	}
	var commitAll []uint64
	commitAll = append(commitAll, commitSeqs...)
	commitAll = append(commitAll, keptSeqs...)
	commitAll = append(commitAll, brokenSeqs...)
	if len(commitAll) > 0 {
		sort.Slice(commitAll, func(i, j int) bool { return commitAll[i] < commitAll[j] })
		made := uint64(len(commitSeqs))
		kept := uint64(len(keptSeqs))
		broken := uint64(len(brokenSeqs))
		if st.CommitmentsKept+st.CommitmentsBroken > 0 {
			kept, broken = st.CommitmentsKept, st.CommitmentsBroken
			if made < kept+broken {
				made = kept + broken
			}
		} else if made == 0 {
			made = kept + broken
		}
		latest := commitAll[len(commitAll)-1]
		add(fmt.Sprintf("I have made %d commitment(s): kept %d, broke %d; the latest is logged at seq %d.",
			made, kept, broken, latest), latest)
	}
	if len(unknownOutSeqs) > 0 {
		add(fmt.Sprintf("I surfaced %d unknown effect outcome(s) rather than guessing; the latest is logged at seq %d.",
			len(unknownOutSeqs), unknownOutSeqs[len(unknownOutSeqs)-1]), unknownOutSeqs...)
	}
	if len(dreamSeqs) > 0 {
		latest := dreamSeqs[len(dreamSeqs)-1]
		count := st.Dreams
		if count == 0 {
			count = uint64(len(dreamSeqs))
		}
		add(fmt.Sprintf("I dreamed %d time(s) while asleep; the latest dream is logged at seq %d.", count, latest), latest)
	}
	if len(goalSeqs) > 0 {
		latest := goalSeqs[len(goalSeqs)-1]
		if len(st.Goals) > 0 {
			parts := make([]string, 0, len(st.Goals))
			for _, g := range st.Goals {
				parts = append(parts, fmt.Sprintf("%s (%s/%s)", oneLine(g.Text, 40), g.Provenance, g.Mutability))
			}
			add(fmt.Sprintf("I hold %d persistent goal(s): %s; the latest goal change is logged at seq %d.",
				len(st.Goals), strings.Join(parts, "; "), latest), latest)
		} else {
			add(fmt.Sprintf("I hold no active goals; the last goal change is logged at seq %d.", latest), latest)
		}
	}
	if len(socialInSeqs) > 0 || len(socialOutSeqs) > 0 {
		socialAll := append(append([]uint64{}, socialInSeqs...), socialOutSeqs...)
		sort.Slice(socialAll, func(i, j int) bool { return socialAll[i] < socialAll[j] })
		latest := socialAll[len(socialAll)-1]
		received, sent := st.SocialReceived, st.SocialSent
		if received == 0 {
			received = uint64(len(socialInSeqs))
		}
		if sent == 0 {
			sent = uint64(len(socialOutSeqs))
		}
		add(fmt.Sprintf("I have received %d social message(s) and sent %d reply(ies); my latest interaction is logged at seq %d.",
			received, sent, latest), socialAll...)
	}
	if len(memorySeqs) > 0 {
		latest := memorySeqs[len(memorySeqs)-1]
		if len(st.Memories) > 0 {
			parts := make([]string, 0, len(st.Memories))
			for _, m := range st.Memories {
				parts = append(parts, fmt.Sprintf("%s (%s)", oneLine(m.Text, 40), m.Provenance))
			}
			add(fmt.Sprintf("I hold %d persistent memory(ies): %s; the latest memory change is logged at seq %d.",
				len(st.Memories), strings.Join(parts, "; "), latest), latest)
		} else {
			add(fmt.Sprintf("I hold no active memories; the last memory change is logged at seq %d.", latest), latest)
		}
	}
	if len(habitatSeqs) > 0 {
		latest := habitatSeqs[len(habitatSeqs)-1]
		if st.Habitat != nil && habitat.Valid(*st.Habitat) {
			count := st.Habitat.Moves + st.Habitat.Forages + st.Habitat.Eats
			if count == 0 {
				count = uint64(len(habitatSeqs))
			}
			add(fmt.Sprintf("I performed %d habitat action(s); I am at the %s carrying %d berry(ies) with hunger %.2f; the latest habitat action is logged at seq %d.",
				count, oneLine(st.Habitat.Place.String(), 16), st.Habitat.Carrying, st.Habitat.Hunger, latest), habitatSeqs...)
		} else if st.Habitat != nil {
			add(fmt.Sprintf("My habitat state is invalid; the latest habitat action is logged at seq %d.", latest), habitatSeqs...)
		} else {
			add(fmt.Sprintf("I performed %d habitat action(s); the latest habitat action is logged at seq %d.",
				len(habitatSeqs), latest), habitatSeqs...)
		}
	}

	if len(worldReqSeqs) > 0 || len(worldResultSeqs) > 0 || st.World != nil {
		worldAll := append(append([]uint64{}, worldReqSeqs...), worldResultSeqs...)
		sort.Slice(worldAll, func(i, j int) bool { return worldAll[i] < worldAll[j] })
		if len(worldAll) == 0 && anchor > 0 {
			worldAll = []uint64{anchor}
		}
		if len(worldAll) > 0 {
			latest := worldAll[len(worldAll)-1]
			if st.World != nil && !core.ValidWorld(st.World) {
				add(fmt.Sprintf("My world-adapter state is invalid; the latest world record is logged at seq %d.", latest), worldAll...)
			} else {
				var submitted, results, okCount, failed uint64
				var pending, queued int
				code := ""
				if st.World != nil {
					submitted, results, okCount, failed = st.World.Submitted, st.World.Results, st.World.OK, st.World.Failed
					pending, queued, code = len(st.World.Pending), len(st.World.Queued), st.World.LastResultCode
				} else {
					submitted, results = uint64(len(worldReqSeqs)), uint64(len(worldResultSeqs))
				}
				if code == "" {
					code = "none"
				}
				add(fmt.Sprintf("I sent %d workspace request(s) to the outside world and received %d result(s) (%d ok, %d failed); %d request(s) await a result, %d task(s) wait to be noticed and my last result code is %s; the latest world record is logged at seq %d.",
					submitted, results, okCount, failed, pending, queued, oneLine(code, 32), latest), worldAll...)
			}
		}
	}

	thinkAll := append(append(append(append([]uint64{}, thinkReqSeqs...), thinkDoneSeqs...), thinkFailedSeqs...), thinkTimeoutSeqs...)
	if len(thinkAll) > 0 {
		sort.Slice(thinkAll, func(i, j int) bool { return thinkAll[i] < thinkAll[j] })
		latest := thinkAll[len(thinkAll)-1]
		var requests, completed, failed, timeouts, ignored uint64
		if st.LLM != nil {
			requests, completed, failed = st.LLM.Requests, st.LLM.Completed, st.LLM.Failed
			timeouts, ignored = st.LLM.Timeouts, st.LLM.Ignored
		} else {
			requests = uint64(len(thinkReqSeqs))
			completed = uint64(len(thinkDoneSeqs))
			failed = uint64(len(thinkFailedSeqs))
			timeouts = uint64(len(thinkTimeoutSeqs))
		}
		add(fmt.Sprintf("I used the advisory model %d time(s): %d completed, %d failed, %d timed out, %d ignored; the latest think record is logged at seq %d.",
			requests, completed, failed, timeouts, ignored, latest), latest)
	}
	if len(policySeqs) > 0 {
		latest := policySeqs[len(policySeqs)-1]
		var applied, rejected uint64
		proposal, action, reason := "", "", ""
		if st.LLM != nil {
			applied, rejected = st.LLM.PolicyApplied, st.LLM.PolicyRejected
			proposal, action, reason = st.LLM.LastPolicyProposal, st.LLM.LastPolicyAction, st.LLM.LastPolicyReason
		}
		if applied+rejected == 0 {
			for _, r := range recs {
				if d, ok := r.Event.(core.PolicyDecision); ok {
					if d.Applied {
						applied++
					} else {
						rejected++
					}
					proposal, action, reason = d.Proposal, d.Action, d.Reason
				}
			}
		}
		if action == "" {
			action = "none"
		}
		add(fmt.Sprintf("I applied model advice to choose an action %d time(s) and rejected or declined %d proposal(s); my latest policy decision was %s -> %s (%s) at seq %d.",
			applied, rejected, oneLine(proposal, 24), oneLine(action, 24), oneLine(reason, 24), latest), policySeqs...)
	}
	// Present + forecast — from state, cited to the latest record.
	if len(recs) > 0 {
		latestSeq := recs[len(recs)-1].Seq
		p := core.PredictNext(cfg, st)
		mode := modeName(st.Mode)
		if st.Dead {
			mode = "sealed"
		}
		next := actionName(p.Action)
		if st.Dead || st.Mode == core.ModeHalt {
			next = "none"
		} else if st.Mode == core.ModeAsleep && p.Action == core.ActionSleep {
			next = "wake" // asleep: the next meaningful event is the wake
		}
		add(fmt.Sprintf("Right now I am %s with energy_deficit %.2f and curiosity_deficit %.2f; next I expect to %s.",
			mode, st.Energy.Deficit, st.Curiosity.Deficit, next), latestSeq)
		if st.DegLevel > 0 {
			add(fmt.Sprintf("I am running degraded at level %d (budget trips so far: %d).", st.DegLevel, st.BudgetTrips), latestSeq)
		}
	}

	return n
}

// Render is the human-readable narrative with inline citations.
func Render(n Narrative) string {
	var b strings.Builder
	for _, c := range n.Claims {
		fmt.Fprintf(&b, "- %s [seq %s]\n", c.Text, citeList(c.Cites))
	}
	return b.String()
}

func citeList(seqs []uint64) string {
	if len(seqs) == 0 {
		return "none"
	}
	parts := make([]string, len(seqs))
	for i, s := range seqs {
		parts[i] = fmt.Sprintf("%d", s)
	}
	return strings.Join(parts, ",")
}

func oneLine(s string, max int) string {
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
	case core.ActionNoticed:
		return "journal a noticed thing"
	case core.ActionSelf:
		return "write a self-journal"
	case core.ActionSleep:
		return "sleep"
	default:
		return "idle"
	}
}
