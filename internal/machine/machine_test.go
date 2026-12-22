package machine_test

import (
	"testing"

	"buddy/internal/machine"
)

func TestReachable(t *testing.T) {
	for _, m := range []machine.Mode{machine.Awake, machine.Asleep, machine.Halt} {
		if !machine.Reachable(m) {
			t.Errorf("mode %d should be reachable", m)
		}
	}
}

func TestHaltFromEveryMode(t *testing.T) {
	for _, from := range []machine.Mode{machine.Awake, machine.Asleep, machine.Halt} {
		to, ok := machine.Next(from, machine.TrigHalt)
		if !ok || to != machine.Halt {
			t.Errorf("Halt not reachable from %d: ok=%v to=%d", from, ok, to)
		}
	}
}

func TestAwakeSleepCycle(t *testing.T) {
	if to, _ := machine.Next(machine.Awake, machine.TrigEnergyHigh); to != machine.Asleep {
		t.Fatalf("awake+energyHigh -> %d, want asleep", to)
	}
	if to, _ := machine.Next(machine.Asleep, machine.TrigEnergyLow); to != machine.Awake {
		t.Fatalf("asleep+energyLow -> %d, want awake", to)
	}
	if to, ok := machine.Next(machine.Awake, machine.TrigRest); !ok || to != machine.Asleep {
		t.Fatalf("awake+rest -> %d (ok=%v), want asleep", to, ok)
	}
}
