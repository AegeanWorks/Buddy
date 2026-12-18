// Package bootrec wires boot.RecoverOrphans to the store: it computes the
// recovery events, appends them, and folds them into state before the briefing.
package bootrec

import (
	"buddy/internal/boot"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/store"
)

// Orphan is one planned effect that reconciliation declared lost.
type Orphan struct {
	ID   string
	Path string
}

// Result summarizes a reconciliation pass.
type Result struct {
	Recovered int
	Orphaned  int
	Denied    bool
	Orphans   []Orphan
}

// Reconcile appends and reduces any orphan-recovery events. The Result reports
// how many effects were reconciled and which were recovered vs orphaned (with
// the orphaned ids/paths and whether confinement denied a path).
//
// All recovery events are folded and appended as ONE fsynced group, so a crash
// mid-reconciliation cannot leave a partially recovered set.
func Reconcile(sess *session.Session, s *store.Store, events []core.Event, check boot.ArtifactChecker) (Result, error) {
	res := Result{}
	recs, denied := boot.RecoverOrphans(events, check)
	res.Denied = denied
	if len(recs) == 0 {
		return res, nil
	}
	for _, e := range recs {
		if d, ok := e.(core.EffectDone); ok {
			if d.OK {
				res.Recovered++
			} else {
				res.Orphaned++
				res.Orphans = append(res.Orphans, Orphan{ID: d.ID, Path: d.Path})
			}
		}
	}
	if res.Orphaned > 0 {
		// A planned effect whose artifact is missing/mismatched must not continue
		// silently: halting is part of the same fsynced recovery group. A
		// confinement denial (tampered/escaping path) is logged as HaltVeto,
		// matching the live effect path; a plain missing/mismatch is HaltAppend.
		reason := core.HaltAppend
		if denied {
			reason = core.HaltVeto
		}
		recs = append(recs, core.Halted{Reason: reason})
	}
	nextSt, em, _ := sess.Preview(recs)
	if err := s.AppendGroup(recs, em, true); err != nil {
		return res, err
	}
	sess.Commit(nextSt)
	return res, nil
}
