package core_test

import (
	"fmt"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestMemoryRememberUpsertForgetCapAndCOW(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Remembered{ID: "m1", Text: "the sky is blue", Provenance: "operator", Ts: 10},
	})
	if len(st.Memories) != 1 || st.Memories[0].ID != "m1" || st.Memories[0].Text != "the sky is blue" || st.Memories[0].Ts != 10 {
		t.Fatalf("Remembered not folded: %+v", st.Memories)
	}
	// Upsert replaces in place.
	st, _, _ = core.Reduce(cfg, st, []core.Event{
		core.Remembered{ID: "m1", Text: "the sea is green", Provenance: "operator", Ts: 11},
	})
	if len(st.Memories) != 1 || st.Memories[0].Text != "the sea is green" {
		t.Fatalf("memory upsert failed: %+v", st.Memories)
	}
	// Cap evicts oldest deterministically.
	for i := 0; i < core.MemoryCap+4; i++ {
		id := fmt.Sprintf("m-%d", i)
		st, _, _ = core.Reduce(cfg, st, []core.Event{
			core.Remembered{ID: id, Text: "note", Provenance: "operator"},
		})
	}
	if len(st.Memories) != core.MemoryCap {
		t.Fatalf("memories not capped: %d > %d", len(st.Memories), core.MemoryCap)
	}
	if st.Memories[0].ID == "m1" {
		t.Fatal("oldest memory should have been evicted by cap")
	}
	// Forget removes from active state (history remains in the log).
	before := len(st.Memories)
	target := st.Memories[0].ID
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Forgotten{ID: target}})
	if len(st.Memories) != before-1 {
		t.Fatalf("Forgotten did not remove memory: %d -> %d", before, len(st.Memories))
	}
	for _, m := range st.Memories {
		if m.ID == target {
			t.Fatalf("forgotten id still active: %s", target)
		}
	}
	// Forgetting a missing id is a no-op; caller state is never mutated (COW).
	pre := core.NewState()
	pre.Memories = []core.Memory{{ID: "keep", Text: "original", Provenance: "operator"}}
	out, _, _ := core.Reduce(cfg, pre, []core.Event{core.Remembered{ID: "new", Text: "added", Provenance: "operator"}})
	if len(pre.Memories) != 1 || pre.Memories[0].Text != "original" {
		t.Fatalf("Reduce mutated caller's Memories slice: %+v", pre.Memories)
	}
	if len(out.Memories) != 2 {
		t.Fatalf("output memories wrong: %+v", out.Memories)
	}
}
