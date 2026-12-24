package core

import (
	"strings"

	"buddy/internal/config"
)

const (
	// WorldSourceWorkspace marks Perceived events from the workspace adapter's
	// inbox channel. Task envelopes are untrusted; only their content hash is
	// logged as the stimulus identity.
	WorldSourceWorkspace = "workspace"
	// WorldSourceHTTP marks Perceived events from the HTTP world adapter's
	// /tasks poll. Task envelopes are untrusted; only their canonical content
	// hash is logged.
	WorldSourceHTTP = "http"
	// WorldEffectRequest is the closed effect type for a workspace request
	// artifact written by the adapter's confined output channel.
	WorldEffectRequest = "world-request"
	// WorldPendingCap bounds the tracked outstanding workspace requests awaiting
	// external results (oldest pending entry is dropped first).
	WorldPendingCap = 16
	// WorldQueuedCap bounds addressed workspace task hashes waiting for the
	// notice slot (e.g. when a previous notice is still pending or the organism
	// halted before deliberating); overflow is surfaced as NovelIgnored.
	WorldQueuedCap = 16
)

// WorldPending is one submitted workspace request awaiting an external result.
type WorldPending struct {
	ID       string `json:"id"`
	TaskHash string `json:"task_hash"`
}

// WorldState is the bounded folded state of the opt-in workspace adapter. Nil
// when disabled so legacy snapshots/checksums stay byte-identical.
type WorldState struct {
	Submitted      uint64         `json:"submitted,omitempty"`
	Results        uint64         `json:"results,omitempty"`
	OK             uint64         `json:"ok,omitempty"`
	Failed         uint64         `json:"failed,omitempty"`
	LastResultCode string         `json:"last_result_code,omitempty"`
	Pending        []WorldPending `json:"pending,omitempty"`
	// Queued holds addressed task hashes that lost the notice slot to an
	// already-pending notice or a halt; they are promoted oldest-first when the
	// slot frees, so addressed tasks are never silently dropped.
	Queued []string `json:"queued,omitempty"`
}

// IsWorldSource reports whether source is an external world adapter task source.
func IsWorldSource(source string) bool {
	return source == WorldSourceWorkspace || source == WorldSourceHTTP
}

// WorldSourceForAdapter returns the Perceived source label for the configured
// adapter name ("" when the adapter is not a world task source).
func WorldSourceForAdapter(adapter string) string {
	switch adapter {
	case config.WorldAdapterWorkspace:
		return WorldSourceWorkspace
	case config.WorldAdapterHTTP:
		return WorldSourceHTTP
	default:
		return ""
	}
}

// WorldSourceEnabled reports whether a Perceived source belongs to the adapter
// currently configured for the organism.
func WorldSourceEnabled(source string, cfg config.Config) bool {
	return source != "" && source == WorldSourceForAdapter(cfg.WorldAdapter)
}

// WorldSourceDelivery returns the delivery class for world-request effects from
// source: HTTP requests are async (network I/O must not block a tick); workspace
// requests stay inline trusted file artifacts.
func WorldSourceDelivery(source string) DeliveryClass {
	if source == WorldSourceHTTP {
		return DeliveryAsync
	}
	return DeliveryInlineTrusted
}

// enqueueWorkspaceTask adds hash to State.World's bounded addressed-task queue
// without duplicates. front re-queues a reclaimed pending notice, dropping the
// newest entry if the queue is full; a normal append returns false when full so
// callers can surface NovelIgnored instead of silently dropping the task.
// A task hash already tracked in Pending (its request was submitted and awaits a
// result) is never queued again: pending and queued must stay disjoint.
// Callers must have cloned the state (and allocated World) before mutating.
func (s *State) enqueueWorkspaceTask(hash string, front bool) bool {
	if s.World == nil || !ValidTaskHash(hash) {
		return false
	}
	for _, p := range s.World.Pending {
		if p.TaskHash == hash {
			return false
		}
	}
	for _, q := range s.World.Queued {
		if q == hash {
			return true
		}
	}
	if len(s.World.Queued) >= WorldQueuedCap {
		if !front {
			return false
		}
		s.World.Queued = s.World.Queued[:WorldQueuedCap-1]
	}
	if front {
		s.World.Queued = append([]string{hash}, s.World.Queued...)
	} else {
		s.World.Queued = append(s.World.Queued, hash)
	}
	return true
}

// ValidEffectID reports whether id has the closed effect-id shape e-<16 hex>.
func ValidEffectID(id string) bool {
	return len(id) == 18 && strings.HasPrefix(id, "e-") && validHexExact(id[2:], 16)
}

// ValidTaskHash reports whether h is a lowercase SHA-256 hex digest.
func ValidTaskHash(h string) bool { return validHexExact(h, 64) }

// ValidWorldResultCode reports whether code is a closed, bounded result token
// ([a-z][a-z0-9_-]{0,31}); it is stored in state and shown in diagnostics.
func ValidWorldResultCode(code string) bool {
	if len(code) == 0 || len(code) > 32 {
		return false
	}
	if code[0] < 'a' || code[0] > 'z' {
		return false
	}
	for i := 1; i < len(code); i++ {
		c := code[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// ValidWorld reports whether a folded world state is internally coherent:
// bounded pending list, valid request ids and task hashes, no duplicate ids,
// and a closed result code. Snapshot validation uses it to fail closed on
// corrupt state.
func ValidWorld(w *WorldState) bool {
	if w == nil {
		return true
	}
	if len(w.Pending) > WorldPendingCap {
		return false
	}
	if w.LastResultCode != "" && !ValidWorldResultCode(w.LastResultCode) {
		return false
	}
	seen := make(map[string]bool, len(w.Pending))
	pendingHash := make(map[string]bool, len(w.Pending))
	for _, p := range w.Pending {
		if !ValidEffectID(p.ID) || !ValidTaskHash(p.TaskHash) || seen[p.ID] {
			return false
		}
		seen[p.ID] = true
		pendingHash[p.TaskHash] = true
	}
	if len(w.Queued) > WorldQueuedCap {
		return false
	}
	queued := make(map[string]bool, len(w.Queued))
	for _, h := range w.Queued {
		if !ValidTaskHash(h) || queued[h] || pendingHash[h] {
			return false
		}
		queued[h] = true
	}
	return true
}
