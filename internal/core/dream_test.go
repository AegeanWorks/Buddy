package core_test

import (
	"reflect"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func dreamState(mode core.Mode) core.State {
	st := core.NewState()
	st.OrganismID = "dreamer"
	st.Curiosity.Deficit = 0
	st.Mode = mode
	st.JournalRefs = []core.Ref{{Hash: "j1", Seq: 1}}
	st.Seen = map[string]uint64{"h1": 1, "h2": 2, "h3": 3}
	st.SeenOrder = []string{"h1", "h2", "h3"}
	return st
}

func TestDreamingDuringAsleepIsDeterministicAndBounded(t *testing.T) {
	cfg := config.Default()
	cfg.DreamEveryS = 1.0
	cfg.TimeScale = 10
	st := dreamState(core.ModeAsleep)
	st.Energy.Deficit = 0.95
	st.NextDreamS = 1.0

	// 2s asleep crosses the 1s cadence: emits one Dreamed event referencing the
	// most recent journal ref then the two most recent Seen hashes (max 3).
	st, em, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 5000, Dt: int64(2 * 1e9)}})
	if st.Mode != core.ModeAsleep {
		t.Fatalf("expected still asleep, got mode %d", st.Mode)
	}
	var dreamed *core.Dreamed
	for _, e := range em {
		if d, ok := e.(core.Dreamed); ok {
			if dreamed != nil {
				t.Fatalf("expected at most one Dreamed event per tick, got %v", em)
			}
			dreamed = &d
		}
	}
	if dreamed == nil {
		t.Fatalf("expected a Dreamed event, emitted=%v", em)
	}
	want := []core.Ref{{Hash: "j1", Seq: 1}, {Hash: "h3", Seq: 3}, {Hash: "h2", Seq: 2}}
	if !reflect.DeepEqual(dreamed.Refs, want) {
		t.Fatalf("dream refs = %+v, want %+v", dreamed.Refs, want)
	}
	if dreamed.Ts != 5000 {
		t.Fatalf("dream ts = %d, want 5000", dreamed.Ts)
	}
	st, _, _ = core.Reduce(cfg, st, em)
	if st.Dreams != 1 || !reflect.DeepEqual(st.LastDreamRefs, want) {
		t.Fatalf("Dreamed not folded: dreams=%d refs=%+v", st.Dreams, st.LastDreamRefs)
	}
	if st.NextDreamS <= 2 {
		t.Fatalf("next dream threshold did not advance: %v", st.NextDreamS)
	}

	// Waking resets the threshold; a further tick while awake emits no dream.
	st.Energy.Deficit = 0.1
	st, em2, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 6000, Dt: int64(2 * 1e9)}})
	if st.Mode != core.ModeAwake || st.NextDreamS != 0 {
		t.Fatalf("wake should reset dream threshold: mode=%d next=%v", st.Mode, st.NextDreamS)
	}
	for _, e := range em2 {
		if _, ok := e.(core.Dreamed); ok {
			t.Fatalf("awake tick must not dream: %v", em2)
		}
	}
}

func TestDreamingDisabledAndEmptyMemory(t *testing.T) {
	// Disabled cadence (0): no Dreamed even when asleep with memory.
	cfg := config.Default()
	cfg.DreamEveryS = 0
	st := dreamState(core.ModeAsleep)
	st.NextDreamS = 0
	st.Energy.Deficit = 0.95
	_, em, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(2 * 1e9)}})
	for _, e := range em {
		if _, ok := e.(core.Dreamed); ok {
			t.Fatal("disabled dreaming emitted Dreamed")
		}
	}

	// Enabled but no remembered material: threshold advances without an event.
	cfg2 := config.Default()
	cfg2.DreamEveryS = 1
	st2 := core.NewState()
	st2.OrganismID = "empty-dream"
	st2.Mode = core.ModeAsleep
	st2.Energy.Deficit = 0.95
	st2.NextDreamS = 1
	st2, em2, _ := core.Reduce(cfg2, st2, []core.Event{core.Tick{Ts: 1, Dt: int64(2 * 1e9)}})
	if st2.NextDreamS <= 1 {
		t.Fatalf("empty-memory dream threshold should advance: %v", st2.NextDreamS)
	}
	for _, e := range em2 {
		if _, ok := e.(core.Dreamed); ok {
			t.Fatal("empty memory must not emit Dreamed")
		}
	}
}

func TestEmptyDreamedIsNoOp(t *testing.T) {
	cfg := config.Default()
	base, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Dreamed{Ts: 1, Refs: []core.Ref{{Hash: "h1", Seq: 2}}},
	})
	for _, ev := range []core.Dreamed{
		{Ts: 2},
		{Ts: 3, Refs: []core.Ref{{Hash: "", Seq: 4}}},
	} {
		out, _, _ := core.Reduce(cfg, base, []core.Event{ev})
		if !reflect.DeepEqual(out, base) {
			t.Fatalf("empty/phantom Dreamed must be a no-op: %+v -> %+v", base, out)
		}
	}
}

func TestDreamFoldIsValueSafe(t *testing.T) {
	cfg := config.Default()
	refs := []core.Ref{{Hash: "a", Seq: 1}, {Hash: "b", Seq: 2}}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Dreamed{Ts: 1, Refs: refs}})
	st.LastDreamRefs[0].Hash = "mutated"
	if refs[0].Hash != "a" {
		t.Fatal("Dreamed fold must not alias the event's refs slice")
	}
}
