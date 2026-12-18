// Package bootrec wires boot.RecoverOrphans to the store: it computes the
// recovery events, appends them, and folds them into state before the briefing.
package bootrec

import (
	"buddy/internal/boot"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/store"
)

// Reconcile appends and reduces any orphan-recovery events. Returns how many
// effects were reconciled and how many were recovered vs orphaned.
//
// All recovery events are folded and appended as ONE fsynced group, so a crash
// mid-reconciliation cannot leave a partially recovered set.
func Reconcile(sess *session.Session, s *store.Store, events []core.Event, check boot.ArtifactChecker) (recovered, orphaned int, err error) {
	recs, denied := boot.RecoverOrphans(events, check)
	if len(recs) == 0 {
		return 0, 0, nil
	}
	for _, e := range recs {
		if d, ok := e.(core.EffectDone); ok {
			if d.OK {
				recovered++
			} else {
				orphaned++
			}
		}
	}
	if orphaned > 0 {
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
		return recovered, orphaned, err
	}
	sess.Commit(nextSt)
	return recovered, orphaned, nil
}
