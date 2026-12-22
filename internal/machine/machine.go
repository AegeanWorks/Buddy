// Package machine is the explicit transition table for Buddy's discrete modes.
// Pure; imports no core types (modes are represented as small ints mirrored
// here). The table is the single source of truth: ordered, first-match wins.
//
// Dead is a sealed terminal flag on the state (core.State.Dead), not a Mode:
// a sealed organism is frozen in Halt and Resume is refused, so it is not a
// transition target of this table.
package machine

// Mode mirrors core.Mode without importing it (see purity gate).
type Mode int

const (
	Awake Mode = iota
	Asleep
	Halt
)

// Trigger is the coarse event class that can move the mode.
type Trigger int

const (
	TrigTick Trigger = iota
	TrigEnergyHigh
	TrigEnergyLow
	TrigHalt
	TrigResume
	TrigMaxSleep
	// TrigRest is a voluntary sleep chosen by the action-loop policy (ADR-059).
	TrigRest
)

// Transition is one ordered rule.
type Transition struct {
	From    Mode
	Trigger Trigger
	To      Mode
}

// table is ordered; first match wins.
var table = []Transition{
	// Halt is reachable from any mode and takes precedence on its trigger.
	{From: Awake, Trigger: TrigHalt, To: Halt},
	{From: Asleep, Trigger: TrigHalt, To: Halt},
	// Resume only leaves Halt; Awake/Asleep resumes match no rule (no-op).
	{From: Halt, Trigger: TrigResume, To: Awake},
	{From: Halt, Trigger: TrigHalt, To: Halt},
	// Physiology-driven.
	{From: Awake, Trigger: TrigEnergyHigh, To: Asleep},
	{From: Awake, Trigger: TrigRest, To: Asleep},
	{From: Asleep, Trigger: TrigEnergyLow, To: Awake},
	{From: Asleep, Trigger: TrigMaxSleep, To: Awake},
	// Ticks never move the mode on their own: there are no Tick rows.
}

// Next returns the destination mode for (from, trigger) using the ordered table,
// and whether a rule matched.
func Next(from Mode, trig Trigger) (Mode, bool) {
	for _, t := range table {
		if t.From == from && t.Trigger == trig {
			return t.To, true
		}
	}
	return from, false
}

// Reachable reports whether mode m is reachable from Awake in the table graph.
func Reachable(m Mode) bool {
	if m == Awake {
		return true
	}
	seen := map[Mode]bool{Awake: true}
	queue := []Mode{Awake}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, t := range table {
			if t.From == cur && !seen[t.To] {
				seen[t.To] = true
				queue = append(queue, t.To)
			}
		}
	}
	return seen[m]
}
