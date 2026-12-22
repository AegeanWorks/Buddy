// Package bootrec wires boot.RecoverOrphans to the store: it computes the
// recovery events, appends them, and folds them into state before the briefing.
package bootrec

import (
	"buddy/internal/boot"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
)

// Orphan is one planned effect reconciliation could not confirm as done:
// either missing/mismatched (orphaned) or unverifiable (unknown outcome).
type Orphan struct {
	ID   string
	Path string
}

// Result summarizes a reconciliation pass.
type Result struct {
	Recovered int
	Orphaned  int
	Unknown   int // started/leased effects whose artifact could not be verified
	Denied    bool
	Orphans   []Orphan
}

// Reconcile appends and reduces any orphan-recovery events. The Result reports
// how many effects were reconciled and which were recovered vs orphaned (with
// the orphaned/unknown ids/paths and whether confinement denied a path).
//
// Orphans contains every unresolved effect (both Orphaned and Unknown counts);
// use the counters for the classification and Orphans only for the ID list.
//
// All recovery events are folded and appended as ONE fsynced group, so a crash
// mid-reconciliation cannot leave a partially recovered set.
func Reconcile(sess *session.Session, s *store.Store, events []core.Event, check boot.ArtifactChecker) (Result, error) {
	res := Result{}
	leaseIDs, lerr := effect.LeaseIDs(s.Dir())
	if lerr != nil {
		return res, lerr
	}
	recov := boot.RecoverOrphansWithLeases(events, check, func(id string) bool {
		return effect.LeaseExists(s.Dir(), id)
	}, leaseIDs)
	res.Denied = recov.Denied
	if len(recov.Events) == 0 {
		if err := effect.ClearLeases(s.Dir()); err != nil {
			return res, err
		}
		return res, nil
	}
	for _, e := range recov.Events {
		switch v := e.(type) {
		case core.EffectDone:
			if v.OK {
				res.Recovered++
			} else {
				res.Orphaned++
				res.Orphans = append(res.Orphans, Orphan{ID: v.ID, Path: v.Path})
			}
		case core.OutcomeUnknown:
			res.Unknown++
			res.Orphans = append(res.Orphans, Orphan{ID: v.ID, Path: v.Path})
		}
	}
	if res.Orphaned > 0 || res.Unknown > 0 {
		// A planned effect whose artifact is missing/mismatched must not continue
		// silently: halting is part of the same fsynced recovery group. A
		// confinement denial (tampered/escaping path) is logged as HaltVeto; an
		// unverifiable started/leased async effect surfaces as HaltUnknown;
		// a plain missing/mismatch is HaltAppend.
		reason := core.HaltAppend
		if res.Denied {
			// A confinement denial is a veto even when the same effect also has an
			// unverifiable (started/leased) outcome; keep the security classification.
			reason = core.HaltVeto
		} else if res.Unknown > 0 {
			reason = core.HaltUnknown
		}
		recov.Events = append(recov.Events, core.Halted{Reason: reason})
	}
	nextSt, em, _ := sess.Preview(recov.Events)
	if err := s.AppendGroup(recov.Events, em, true); err != nil {
		return res, err
	}
	sess.Commit(nextSt)
	if err := effect.ClearLeases(s.Dir()); err != nil {
		return res, err
	}
	return res, nil
}
