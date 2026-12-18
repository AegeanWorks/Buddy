package core_test

import (
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/machine"
)

// TestMachineModeMirrorsCoreMode pins the numeric mirror between core.Mode and
// machine.Mode (machine cannot import core because of the helper purity gate).
func TestMachineModeMirrorsCoreMode(t *testing.T) {
	pairs := []struct {
		core core.Mode
		mach machine.Mode
	}{
		{core.ModeAwake, machine.Awake},
		{core.ModeAsleep, machine.Asleep},
		{core.ModeHalt, machine.Halt},
	}
	for _, p := range pairs {
		if machine.Mode(p.core) != p.mach {
			t.Fatalf("machine.Mode(core.Mode %d) = %d, want %d", p.core, machine.Mode(p.core), p.mach)
		}
	}
}

func wantNext(t *testing.T, from core.Mode, trig machine.Trigger) core.Mode {
	t.Helper()
	to, ok := machine.Next(machine.Mode(from), trig)
	if !ok {
		t.Fatalf("no machine row for mode %d trigger %d", from, trig)
	}
	return core.Mode(to)
}

// TestModeTransitionsMatchMachineTable drives every mode edge through Reduce and
// asserts the destination equals internal/machine's explicit table (the single
// source of truth). Plan §3: Halt from every mode, Resume only leaves Halt, the
// max-sleep watchdog fires, Ticks never move the mode on their own, Dead seals.
func TestModeTransitionsMatchMachineTable(t *testing.T) {
	t.Run("awake energy high sleeps", func(t *testing.T) {
		cfg := config.Default()
		st := core.NewState()
		st.OrganismID = "m"
		st.Energy.Deficit = 0.7 // one 60 s tick at scale 10 crosses EnergySleepAt
		out, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(60 * 1e9)}})
		if want := wantNext(t, core.ModeAwake, machine.TrigEnergyHigh); out.Mode != want {
			t.Fatalf("mode after sleep tick = %d, want %d", out.Mode, want)
		}
	})

	t.Run("asleep energy low wakes", func(t *testing.T) {
		cfg := config.Default()
		st := core.NewState()
		st.OrganismID = "m"
		st.Mode = core.ModeAsleep
		st.Energy.Deficit = 0.21 // one tick of restore crosses WakeThreshold (0.2)
		out, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(1e9)}})
		if want := wantNext(t, core.ModeAsleep, machine.TrigEnergyLow); out.Mode != want {
			t.Fatalf("mode after rested wake = %d, want %d", out.Mode, want)
		}
	})

	t.Run("asleep watchdog wakes", func(t *testing.T) {
		cfg := config.Default()
		cfg.AsleepRestorePerSec = 0 // no restore: only the watchdog can wake it
		cfg.MaxSleepS = 10
		cfg.TimeScale = 1
		st := core.NewState()
		st.OrganismID = "m"
		st.Mode = core.ModeAsleep
		st.Energy.Deficit = 0.9
		out, _, _ := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(11 * 1e9)}})
		if want := wantNext(t, core.ModeAsleep, machine.TrigMaxSleep); out.Mode != want {
			t.Fatalf("mode after watchdog wake = %d, want %d", out.Mode, want)
		}
	})

	t.Run("halted from every mode", func(t *testing.T) {
		cfg := config.Default()
		for _, from := range []core.Mode{core.ModeAwake, core.ModeAsleep, core.ModeHalt} {
			st := core.NewState()
			st.OrganismID = "m"
			st.Mode = from
			st.PredPending = true
			out, _, _ := core.Reduce(cfg, st, []core.Event{core.Halted{Reason: core.HaltVeto}})
			if want := wantNext(t, from, machine.TrigHalt); out.Mode != want {
				t.Errorf("Halt from mode %d -> %d, want %d", from, out.Mode, want)
			}
			if out.PredPending {
				t.Errorf("Halt from mode %d left a pending forecast", from)
			}
		}
	})

	t.Run("failed effect halts", func(t *testing.T) {
		cfg := config.Default()
		st := core.NewState()
		st.OrganismID = "m"
		out, _, _ := core.Reduce(cfg, st, []core.Event{core.EffectDone{ID: "e1", OK: false, Reason: "denied"}})
		if want := wantNext(t, core.ModeAwake, machine.TrigHalt); out.Mode != want {
			t.Fatalf("failed effect -> mode %d, want %d", out.Mode, want)
		}
	})

	t.Run("degradation rung 4 halts", func(t *testing.T) {
		cfg := config.Default()
		st := core.NewState()
		st.OrganismID = "m"
		out, _, _ := core.Reduce(cfg, st, []core.Event{core.Degraded{Level: 4, Reason: "over-budget"}})
		if want := wantNext(t, core.ModeAwake, machine.TrigHalt); out.Mode != want {
			t.Fatalf("rung-4 -> mode %d, want %d", out.Mode, want)
		}
	})

	t.Run("resume only leaves halt", func(t *testing.T) {
		cfg := config.Default()
		for _, from := range []core.Mode{core.ModeAwake, core.ModeAsleep, core.ModeHalt} {
			st := core.NewState()
			st.OrganismID = "m"
			st.Mode = from
			st.DegLevel = 4
			out, _, _ := core.Reduce(cfg, st, []core.Event{core.Resume{Cause: core.CauseOperator}})
			want := from // Awake/Asleep resumes are table no-ops, Halt resumes to Awake
			if to, ok := machine.Next(machine.Mode(from), machine.TrigResume); ok {
				want = core.Mode(to)
			}
			if out.Mode != want {
				t.Errorf("Resume from mode %d -> %d, want %d", from, out.Mode, want)
			}
			if from == core.ModeHalt && out.DegLevel != 0 {
				t.Errorf("Resume from Halt did not clear DegLevel: %d", out.DegLevel)
			}
			if from != core.ModeHalt && out.DegLevel != 4 {
				t.Errorf("Resume outside Halt cleared DegLevel: %d", out.DegLevel)
			}
		}
	})

	t.Run("dead seals in halt and blocks resume", func(t *testing.T) {
		cfg := config.Default()
		for _, from := range []core.Mode{core.ModeAwake, core.ModeAsleep, core.ModeHalt} {
			st := core.NewState()
			st.OrganismID = "m"
			st.Mode = from
			out, _, _ := core.Reduce(cfg, st, []core.Event{core.Dead{Ts: 1}})
			if want := wantNext(t, from, machine.TrigHalt); out.Mode != want || !out.Dead {
				t.Errorf("Dead from mode %d -> mode=%d dead=%v, want %d/true", from, out.Mode, out.Dead, want)
			}
			rev, _, _ := core.Reduce(cfg, out, []core.Event{core.Resume{Cause: core.CauseOperator}})
			if rev.Mode != core.ModeHalt || !rev.Dead {
				t.Errorf("Resume revived a sealed organism: mode=%d dead=%v", rev.Mode, rev.Dead)
			}
		}
	})

	t.Run("replay-stable wake and slept records follow the table", func(t *testing.T) {
		cfg := config.Default()
		for _, from := range []core.Mode{core.ModeAwake, core.ModeAsleep, core.ModeHalt} {
			st := core.NewState()
			st.OrganismID = "m"
			st.Mode = from
			wakeOut, _, _ := core.Reduce(cfg, st, []core.Event{core.Wake{Cause: core.CauseScheduled}})
			wakeWant := from
			if to, ok := machine.Next(machine.Mode(from), machine.TrigEnergyLow); ok {
				wakeWant = core.Mode(to)
			}
			if wakeOut.Mode != wakeWant {
				t.Errorf("Wake record from mode %d -> %d, want %d", from, wakeOut.Mode, wakeWant)
			}
			sleptOut, _, _ := core.Reduce(cfg, st, []core.Event{core.Slept{Energy: 0.9}})
			sleptWant := from
			if to, ok := machine.Next(machine.Mode(from), machine.TrigEnergyHigh); ok {
				sleptWant = core.Mode(to)
			}
			if sleptOut.Mode != sleptWant {
				t.Errorf("Slept record from mode %d -> %d, want %d", from, sleptOut.Mode, sleptWant)
			}
		}
	})

	t.Run("tick is a no-op on halt", func(t *testing.T) {
		cfg := config.Default()
		st := core.NewState()
		st.OrganismID = "m"
		st.Mode = core.ModeHalt
		out, _, reqs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(1e9)}})
		if out.Mode != core.ModeHalt || out.TickCount != 0 || len(reqs) != 0 {
			t.Fatalf("halted Tick must be a pure no-op: mode=%d ticks=%d reqs=%d", out.Mode, out.TickCount, len(reqs))
		}
	})
}
