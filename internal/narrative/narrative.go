// Package narrative builds a citation-backed story of Buddy from its own log.
// Every claim carries the event seq positions it is derived from — prose is a
// VIEW over the log, never an authority that can drift from it. No language
// model: the wording is templated, the facts and their citations are exact.
package narrative

import (
	"fmt"
	"strings"

	"buddy/internal/config"
	"buddy/internal/core"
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
			add(fmt.Sprintf("I am %s (%s), and my beginning is recorded at seq %d.", g.OrganismID, g.SoftIdentity, r.Seq), r.Seq)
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
		add(fmt.Sprintf("I am made to sleep when energy passes %.2f and to notice when salience reaches %.2f.", cfg.EnergySleepAt, core.EffectiveNoticeThr(cfg, st)), anchor)
	}

	// History — folded facts, citing the records that produced them.
	var journalSeqs, sleepSeqs, wakeSeqs, ignoredSeqs, tunedSeqs, truncSeqs []uint64
	for _, r := range recs {
		switch r.Event.(type) {
		case core.EffectDone:
			if d := r.Event.(core.EffectDone); d.OK {
				journalSeqs = append(journalSeqs, r.Seq)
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
		}
	}

	if len(journalSeqs) > 0 {
		latest := journalSeqs[len(journalSeqs)-1]
		count := st.JournalCount // deduped total (duplicate EffectDone IDs are folded once)
		if count == 0 {
			count = uint64(len(journalSeqs))
		}
		add(fmt.Sprintf("I have journalled %d time(s); my most recent entry is logged at seq %d.", count, latest), latest)
	} else if anchor > 0 {
		add("I have not journalled anything yet.", anchor)
	}
	// Sleeps are now a first-class record (Slept), not inferred from Wake counts.
	if len(sleepSeqs) > 0 {
		add(fmt.Sprintf("I have slept %d time(s) and woken %d time(s); my last sleep is logged at seq %d.",
			len(sleepSeqs), len(wakeSeqs), sleepSeqs[len(sleepSeqs)-1]), sleepSeqs[len(sleepSeqs)-1])
	}
	if len(ignoredSeqs) > 0 {
		add(fmt.Sprintf("I have let %d novelty(ies) pass unrecorded (e.g. seq %d).", len(ignoredSeqs), ignoredSeqs[0]), ignoredSeqs[0])
	}
	if len(tunedSeqs) > 0 {
		thr := core.EffectiveNoticeThr(cfg, st)
		add(fmt.Sprintf("I have retuned my own sensitivity %d time(s); I now notice at salience>=%.2f (last change at seq %d).",
			len(tunedSeqs), thr, tunedSeqs[len(tunedSeqs)-1]), tunedSeqs[len(tunedSeqs)-1])
	}
	if len(truncSeqs) > 0 {
		add(fmt.Sprintf("A torn tail of my log was cut %d time(s) and the chain resumed; the last cut is logged at seq %d.",
			len(truncSeqs), truncSeqs[len(truncSeqs)-1]), truncSeqs[len(truncSeqs)-1])
	}

	// Present + forecast — from state, cited to the latest record.
	if len(recs) > 0 {
		latestSeq := recs[len(recs)-1].Seq
		p := core.PredictNext(cfg, st)
		mode := modeName(st.Mode)
		if st.Dead {
			mode = "sealed"
		}
		add(fmt.Sprintf("Right now I am %s with energy %.2f and curiosity %.2f; next I expect to %s.",
			mode, st.Energy.Deficit, st.Curiosity.Deficit, actionName(p.Action)), latestSeq)
		if st.DegLevel > 0 {
			add(fmt.Sprintf("I am running degraded at level %d after %d budget trip(s).", st.DegLevel, st.BudgetTrips), latestSeq)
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

func modeName(m core.Mode) string {
	switch m {
	case core.ModeAwake:
		return "awake"
	case core.ModeAsleep:
		return "asleep"
	default:
		return "halted"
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
