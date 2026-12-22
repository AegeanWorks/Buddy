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

// Recovery is the result of boot orphan reconciliation.
type Recovery struct {
	Events  []core.Event
	Denied  bool
	Unknown bool // at least one started/leased effect had an unverifiable artifact
}

// RecoverOrphansEx reconciles planned effects without a terminal record:
//
//	planned + artifact matches hash -> EffectDone{OK:true, reason:"recovered"}
//	planned + artifact missing/mismatch:
//	  - if the effect was started or still holds a reserve lease -> OutcomeUnknown
//	    (surfaced, never guessed)
//	  - otherwise -> EffectDone{OK:false, reason:"orphaned"}
//
// Recovery is pure given check and leaseExists.
func RecoverOrphansEx(events []core.Event, check ArtifactChecker, leaseExists func(id string) bool) Recovery {
	return recoverOrphans(events, check, leaseExists, nil)
}

// RecoverOrphansWithLeases is RecoverOrphansEx plus the ids discovered from the
// lease directory, so a lease-only/started-only effect with a missing
// EffectPlanned record is surfaced as Unknown rather than silently dropped.
func RecoverOrphansWithLeases(events []core.Event, check ArtifactChecker, leaseExists func(id string) bool, leaseIDs []string) Recovery {
	return recoverOrphans(events, check, leaseExists, leaseIDs)
}

func recoverOrphans(events []core.Event, check ArtifactChecker, leaseExists func(id string) bool, leaseIDs []string) Recovery {
	planned := map[string]core.EffectPlanned{}
	settled := map[string]bool{} // EffectDone or OutcomeUnknown already resolves it
	started := map[string]bool{}
	leased := map[string]bool{}
	for _, id := range leaseIDs {
		if id != "" {
			leased[id] = true
		}
	}
	for _, e := range events {
		switch v := e.(type) {
		case core.EffectPlanned:
			planned[v.ID] = v
		case core.EffectStarted:
			started[v.ID] = true
		case core.EffectDone:
			settled[v.ID] = true
		case core.OutcomeUnknown:
			settled[v.ID] = true
		}
	}
	idSet := map[string]bool{}
	for id := range planned {
		if !settled[id] {
			idSet[id] = true
		}
	}
	// A started/leased effect whose EffectPlanned record is missing (torn or
	// corrupt log, or lease-only crash) must still be surfaced, never dropped.
	for id := range started {
		if !settled[id] {
			idSet[id] = true
		}
	}
	for id := range leased {
		if !settled[id] {
			idSet[id] = true
		}
	}
	var ids []string
	for id := range idSet {
		ids = append(ids, id)
	}
	// Deterministic order: map iteration order must not decide the seq positions
	// of recovery records (replay has to be identical across runs).
	sort.Strings(ids)
	// Recovered (OK) done records come BEFORE unknown/failed records: recovered
	// journals apply before any unknown-outcome or orphan halt. Order stays
	// deterministic (sorted ids within each group, OK -> unknown -> failed).
	var okOut, unkOut, failOut []core.Event
	deniedAny, unknownAny := false, false
	for _, id := range ids {
		p, planKnown := planned[id]
		if !planKnown {
			unknownAny = true
			unkOut = append(unkOut, core.OutcomeUnknown{ID: id, Reason: "missing-plan"})
			continue
		}
		matched, denied := false, false
		if check != nil {
			matched, denied = check(p.Path, p.ContentHash)
		}
		if denied {
			deniedAny = true
			matched = false // denial is authoritative even if a checker also reported a match
		}
		if matched {
			okOut = append(okOut, core.EffectDone{ID: id, OK: true, Path: p.Path, Hash: p.ContentHash, Reason: "recovered", Type: p.Type, To: p.To, TaskHash: p.TaskHash})
		} else if started[id] || leased[id] || (leaseExists != nil && leaseExists(id)) {
			unknownAny = true
			unkOut = append(unkOut, core.OutcomeUnknown{ID: id, Path: p.Path, Reason: "outcome-unknown"})
		} else {
			failOut = append(failOut, core.EffectDone{ID: id, OK: false, Path: p.Path, Reason: core.EffectReasonOrphaned, Type: p.Type, To: p.To, TaskHash: p.TaskHash})
		}
	}
	evs := append(append(okOut, unkOut...), failOut...)
	return Recovery{Events: evs, Denied: deniedAny, Unknown: unknownAny}
}

// RecoverOrphans returns the classic v1 recovery events (no lease/started
// awareness): planned + match -> recovered EffectDone; planned + missing ->
// orphaned failed EffectDone. It wraps RecoverOrphansEx for compatibility.
func RecoverOrphans(events []core.Event, check ArtifactChecker) ([]core.Event, bool) {
	r := RecoverOrphansEx(events, check, nil)
	return r.Events, r.Denied
}
