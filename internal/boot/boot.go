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
// content hash. Injected so boot has no hard I/O dependency and stays testable.
type ArtifactChecker func(path, contentHash string) bool

// RecoverOrphans returns the EffectDone events needed to resolve effects that were
// planned but have no terminal record. It is pure given the checker.
//
//	planned + artifact matches hash  -> EffectDone{OK:true,  reason:"recovered"}
//	planned + artifact missing/mismatch -> EffectDone{OK:false, reason:"orphaned"}
func RecoverOrphans(events []core.Event, check ArtifactChecker) []core.Event {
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
	var out []core.Event
	for _, id := range ids {
		p := planned[id]
		if check != nil && check(p.Path, p.ContentHash) {
			out = append(out, core.EffectDone{ID: id, OK: true, Path: p.Path, Hash: p.ContentHash, Reason: "recovered"})
		} else {
			out = append(out, core.EffectDone{ID: id, OK: false, Path: p.Path, Reason: core.EffectReasonOrphaned})
		}
	}
	return out
}
