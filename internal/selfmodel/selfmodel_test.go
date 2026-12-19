package selfmodel_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/selfmodel"
)

func TestDescribeForecastAwakeIdle(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-x"
	st.SoftIdentity = "curious"
	f := selfmodel.Describe(cfg, st, 5)
	if f.NextAction != "journal-self" && f.NextAction != "sleep" {
		t.Fatalf("expected a forward-looking next action, got %q", f.NextAction)
	}
	if !f.Alive {
		t.Fatal("fresh awake state should be alive")
	}
	out := selfmodel.Render(f, cfg)
	for _, want := range []string{"Buddy buddy-x", "awake", "next:", "self:"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
}

func TestRenderCommitments(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-c"
	st.CommitmentsKept = 3
	st.CommitmentsBroken = 1
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "h123"
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 9), cfg)
	for _, want := range []string{"kept 3/4 commitments", "intent: committed to journal-noticed (h123)"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
}

func TestRenderAsyncState(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-a"
	st.ActiveEffectID = "e-0000000000000b01"
	st.OutcomesUnknown = 1
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 7), cfg)
	for _, want := range []string{"async effect e-0000000000000b01 in flight", "1 effect outcome(s) unverified"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q:\n%s", want, out)
		}
	}
}

func TestRenderGoals(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-g"
	st.Goals = []core.Goal{{ID: "g-1", Text: "rest well\nplease", Provenance: "operator", Mutability: core.GoalMutabilityFixed}}
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 4), cfg)
	if !strings.Contains(out, "goal:  rest well please (operator/fixed)") {
		t.Fatalf("goal line missing/sanitized wrong:\n%s", out)
	}
}

func TestRenderDreams(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-d"
	st.Dreams = 2
	st.LastDreamRefs = []core.Ref{{Hash: "a", Seq: 1}, {Hash: "b", Seq: 2}}
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 5), cfg)
	if !strings.Contains(out, "2 dream episode(s) while asleep; last recombined 2 memory ref(s)") {
		t.Fatalf("dream line missing:\n%s", out)
	}
}

func TestRenderStage(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-s"
	out := selfmodel.Render(selfmodel.Describe(cfg, st, 3), cfg)
	if !strings.Contains(out, "stage: awake.exploring") {
		t.Fatalf("stage line missing:\n%s", out)
	}
}

func TestForecastAsleep(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-x"
	st.Mode = core.ModeAsleep
	st.Energy.Deficit = 0.9
	p := core.PredictNext(cfg, st)
	if p.Action != core.ActionSleep || p.ETASeconds <= 0 {
		t.Fatalf("asleep should predict wake with ETA>0, got action=%v eta=%v", p.Action, p.ETASeconds)
	}
}

func TestForecastPendingNotice(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-x"
	st.PendingNotice = "abc"
	p := core.PredictNext(cfg, st)
	if p.Action != core.ActionNoticed || p.ETASeconds != 0 {
		t.Fatalf("pending notice should predict immediate noticed, got %v %v", p.Action, p.ETASeconds)
	}
}

// The forecast must match what actually happens (self-model accuracy), whatever
// the prediction is: advance past the forecast ETA and confirm it manifests.
func TestForecastMatchesReality(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-x"
	p := core.PredictNext(cfg, st)
	if p.ETASeconds >= 1e9 {
		t.Fatalf("expected a finite forecast, got %v", p.ETASeconds)
	}

	ticks := int(p.ETASeconds/0.5) + 4
	sawSelfReq := false
	for i := 0; i < ticks; i++ {
		var emitted []core.Event
		var reqs []core.EffectRequested
		st, emitted, reqs = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: int64(i) * 500, Dt: 500 * 1e6}})
		if len(emitted) > 0 {
			st, _, _ = core.Reduce(cfg, st, emitted)
		}
		if len(reqs) > 0 && reqs[0].KindName == "self" {
			sawSelfReq = true
		}
	}

	switch p.Action {
	case core.ActionSleep:
		// Reaching here either asleep now, or already slept-and-woke within the span.
		if st.Mode != core.ModeAsleep && st.SleepCount == 0 {
			t.Fatalf("forecast sleep in %.0fs but never slept", p.ETASeconds)
		}
	case core.ActionSelf:
		if !sawSelfReq {
			t.Fatalf("forecast self-journal in %.0fs but none happened", p.ETASeconds)
		}
	default:
		t.Fatalf("unexpected forecast action %v", p.Action)
	}
}
