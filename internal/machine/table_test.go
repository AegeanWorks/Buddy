package machine

import "testing"

// TestTableRowsAreOrderedAndUnique guards the ordered first-match contract: no
// (From, Trigger) pair may appear twice (a duplicate after the first would be
// unreachable), and every row is what Next returns.
func TestTableRowsAreOrderedAndUnique(t *testing.T) {
	seen := make(map[[2]int]bool)
	for _, tr := range table {
		key := [2]int{int(tr.From), int(tr.Trigger)}
		if seen[key] {
			t.Fatalf("duplicate transition for from=%d trigger=%d", tr.From, tr.Trigger)
		}
		seen[key] = true
		to, ok := Next(tr.From, tr.Trigger)
		if !ok || to != tr.To {
			t.Fatalf("row (%d,%d)->%d not returned by Next: ok=%v to=%d", tr.From, tr.Trigger, tr.To, ok, to)
		}
	}
}

// TestAllModesAndTriggersCovered pins the full state x trigger grid from plan
// §3, so every transition (and every no-op) is exercised.
func TestAllModesAndTriggersCovered(t *testing.T) {
	cases := []struct {
		from Mode
		trig Trigger
		to   Mode
		ok   bool
	}{
		{Awake, TrigHalt, Halt, true},
		{Awake, TrigResume, Awake, false},
		{Awake, TrigEnergyHigh, Asleep, true},
		{Awake, TrigRest, Asleep, true},
		{Awake, TrigTick, Awake, false},
		{Awake, TrigEnergyLow, Awake, false},
		{Awake, TrigMaxSleep, Awake, false},

		{Asleep, TrigHalt, Halt, true},
		{Asleep, TrigResume, Asleep, false},
		{Asleep, TrigEnergyLow, Awake, true},
		{Asleep, TrigMaxSleep, Awake, true},
		{Asleep, TrigTick, Asleep, false},
		{Asleep, TrigEnergyHigh, Asleep, false},
		{Asleep, TrigRest, Asleep, false},

		{Halt, TrigHalt, Halt, true},
		{Halt, TrigResume, Awake, true},
		{Halt, TrigTick, Halt, false},
		{Halt, TrigEnergyHigh, Halt, false},
		{Halt, TrigEnergyLow, Halt, false},
		{Halt, TrigMaxSleep, Halt, false},
		{Halt, TrigRest, Halt, false},
	}
	// 3 modes x 7 triggers = 21 pairs, all covered above.
	if len(cases) != 21 {
		t.Fatalf("expected 21 pairs, got %d", len(cases))
	}
	exercised := make(map[[2]int]bool)
	for _, c := range cases {
		to, ok := Next(c.from, c.trig)
		if ok != c.ok {
			t.Errorf("Next(%d,%d) matched=%v, want %v", c.from, c.trig, ok, c.ok)
			continue
		}
		if ok && to != c.to {
			t.Errorf("Next(%d,%d)=%d, want %d", c.from, c.trig, to, c.to)
			continue
		}
		if ok {
			exercised[[2]int{int(c.from), int(c.trig)}] = true
		}
	}
	for _, tr := range table {
		if !exercised[[2]int{int(tr.From), int(tr.Trigger)}] {
			t.Errorf("table row (%d,%d)->%d is not exercised", tr.From, tr.Trigger, tr.To)
		}
	}
}

// Plan §3: Halt reachable from every mode; Resume only leaves Halt (no rule for
// Awake/Asleep); watchdog fires (TrigMaxSleep wakes Asleep); Ticks never move the
// mode on their own (no Tick rule).
func TestPlanStateMachineProperties(t *testing.T) {
	for _, from := range []Mode{Awake, Asleep, Halt} {
		if to, ok := Next(from, TrigHalt); !ok || to != Halt {
			t.Errorf("%d + Halt = %d (ok=%v), want Halt", from, to, ok)
		}
	}
	if to, ok := Next(Halt, TrigResume); !ok || to != Awake {
		t.Errorf("Halt + Resume = %d (ok=%v), want Awake", to, ok)
	}
	for _, from := range []Mode{Awake, Asleep} {
		if to, ok := Next(from, TrigResume); ok || to != from {
			t.Errorf("Resume from mode %d must match no rule and stay put: to=%d ok=%v", from, to, ok)
		}
	}
	if to, ok := Next(Asleep, TrigMaxSleep); !ok || to != Awake {
		t.Errorf("watchdog (Asleep + MaxSleep) = %d (ok=%v), want Awake", to, ok)
	}
	for _, from := range []Mode{Awake, Asleep, Halt} {
		if to, ok := Next(from, TrigTick); ok || to != from {
			t.Errorf("Tick must match no rule and never move mode %d: to=%d ok=%v", from, to, ok)
		}
	}
	for _, m := range []Mode{Awake, Asleep, Halt} {
		if !Reachable(m) {
			t.Errorf("mode %d is not reachable from Awake", m)
		}
	}
}
