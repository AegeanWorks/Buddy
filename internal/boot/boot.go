// Package boot reconstructs the organism's state from its log and reconciles
// effects that were planned but never confirmed (a crash between "effect ran" and
// "EffectDone logged"). Reconciliation is evidence-based: it checks the artifact
// on disk against the planned content hash — it never guesses.
package boot

import (
	"sort"

	"buddy/internal/core"
)

// ArtifactChecker reports whether the file at path exists with exactly the given
// content hash, and whether the path was DENIED by confinement (as opposed to
// merely missing/mismatched). Injected so boot has no hard I/O dependency and
// stays testable.
type ArtifactChecker func(path, contentHash string) (matched, denied bool)

// RecoverOrphans returns the EffectDone events needed to resolve effects that were
// planned but have no terminal record, plus whether any path was DENIED by
// confinement (so the caller can pick the veto halt reason). Pure given check.
//
//	planned + artifact matches hash  -> EffectDone{OK:true,  reason:"recovered"}
//	planned + artifact missing/mismatch -> EffectDone{OK:false, reason:"orphaned"}
func RecoverOrphans(events []core.Event, check ArtifactChecker) ([]core.Event, bool) {
	planned := map[string]core.EffectPlanned{}
	done := map[string]bool{}
	for _, e := range events {
		switch v := e.(type) {
		case core.EffectPlanned:
			planned[v.ID] = v
		case core.EffectDone:
			done[v.ID] = true
		}
	}
	var ids []string
	for id := range planned {
		if !done[id] {
			ids = append(ids, id)
		}
	}
	// Deterministic order: map iteration order must not decide the seq positions
	// of recovery records (replay has to be identical across runs).
	sort.Strings(ids)
	// Recovered (OK) done records come BEFORE orphaned failures: a failed
	// EffectDone is terminal in the fold, so a recovered journal must be applied
	// before any orphan halts the organism. Order stays deterministic (sorted ids
	// within each group, OK group first).
	var okOut, failOut []core.Event
	deniedAny := false
	for _, id := range ids {
		p := planned[id]
		matched, denied := false, false
		if check != nil {
			matched, denied = check(p.Path, p.ContentHash)
		}
		if matched {
			okOut = append(okOut, core.EffectDone{ID: id, OK: true, Path: p.Path, Hash: p.ContentHash, Reason: "recovered"})
		} else {
			if denied {
				deniedAny = true
			}
			failOut = append(failOut, core.EffectDone{ID: id, OK: false, Path: p.Path, Reason: core.EffectReasonOrphaned})
		}
	}
	return append(okOut, failOut...), deniedAny
}
