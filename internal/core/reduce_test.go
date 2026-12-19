package core_test

import (
	"reflect"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
)

func reduceAll(cfg config.Config, st core.State, evs []core.Event) core.State {
	s, _, _ := core.Reduce(cfg, st, evs)
	return s
}

func TestClonePreservesEmptySliceNilness(t *testing.T) {
	st := core.NewState()
	st.SeenOrder = []string{}
	st.JournalRefs = []core.Ref{}
	st.AppliedOrder = []string{}
	st.Goals = []core.Goal{}
	st.LastDreamRefs = []core.Ref{}
	st.Peers = []core.Peer{}
	st.Memories = []core.Memory{}
	c := st.Clone()
	if !reflect.DeepEqual(st, c) {
		t.Fatalf("clone changed empty non-nil slices:\nin=%+v\nout=%+v", st, c)
	}
}

func TestCommitmentDeadlineAndNewNoticeEmitOneBroken(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Curiosity.Deficit = 1.0
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "old"
	st.CommitmentDeadlineS = 1
	st.AwakeSeconds = 2
	st.PendingNotice = "old"
	_, em, _ := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "new", IsNovel: true},
		core.Tick{Ts: 1000, Dt: 1},
	})
	broken := 0
	for _, ev := range em {
		if b, ok := ev.(core.CommitmentBroken); ok {
			broken++
			if b.Reason != "deadline" {
				t.Fatalf("unexpected commitment break reason %q, emitted=%v", b.Reason, em)
			}
		}
	}
	if broken != 1 {
		t.Fatalf("deadline plus new notice must emit exactly one CommitmentBroken, got %d (emitted=%v)", broken, em)
	}
}

func TestReplayEqualityIncremental(t *testing.T) {
	cfg := config.Default()
	evs := []core.Event{
		core.Genesis{OrganismID: "buddy-1", SoftIdentity: "curious"},
		core.Tick{Ts: 1, Dt: int64(1e9)},
		core.Perceived{Source: "inbox", Hash: "h1", Size: 10, IsNovel: true},
		core.EffectDone{ID: "e1", OK: true, Hash: "jh1"},
		core.Tick{Ts: 2, Dt: int64(1e9)},
		core.Halted{Reason: core.HaltVeto},
		core.Resume{Cause: core.CauseOperator},
	}
	all, _, _ := core.Reduce(cfg, core.NewState(), evs)

	st := core.NewState()
	i := 0
	for i < len(evs) {
		st, _, _ = core.Reduce(cfg, st, evs[i:i+1])
		i++
	}
	if !reflect.DeepEqual(all, st) {
		t.Fatalf("incremental reduce != batch reduce\nbatch=%+v\nincr=%+v", all, st)
	}
}

func TestReducerDelta(t *testing.T) {
	cfg := config.Default()
	bigTick := core.Tick{Ts: 1, Dt: 1000 * int64(1e9)}
	cases := []struct {
		name string
		pre  []core.Event
		ev   core.Event
	}{
		{"Genesis", nil, core.Genesis{OrganismID: "b1", SoftIdentity: "s"}},
		{"Tick", nil, core.Tick{Ts: 1, Dt: int64(1e9)}},
		{"Perceived", nil, core.Perceived{Hash: "h1", IsNovel: true}},
		{"EffectDone", nil, core.EffectDone{ID: "e1", OK: true, Hash: "jh1"}},
		{"NovelIgnored", nil, core.NovelIgnored{Hash: "h", Salience: 0.1}},
		{"EffectPlanned", nil, core.EffectPlanned{ID: "e", ContentHash: "c"}},
		{"EffectStarted", nil, core.EffectStarted{ID: "e"}},
		{"OutcomeUnknown", nil, core.OutcomeUnknown{ID: "e", Reason: "outcome-unknown"}},
		{"Halted", nil, core.Halted{Reason: core.HaltVeto}},
		{"Briefing", nil, core.Briefing{OrganismID: "b1"}},
		{"ResumeNote", nil, core.ResumeNote{Ts: 1}},
		{"Dead", nil, core.Dead{Ts: 1}},
		{"ClockJump", nil, core.ClockJump{Dt: 1}},
		{"Wake", []core.Event{bigTick}, core.Wake{Cause: core.CauseScheduled}},
		{"Slept", nil, core.Slept{Energy: 0.9}},
		{"Committed", nil, core.Committed{Action: core.ActionNoticed, Target: "h", DeadlineS: 440}},
		{"CommitmentKept", []core.Event{core.Committed{Action: core.ActionNoticed, Target: "h", DeadlineS: 440}}, core.CommitmentKept{Action: core.ActionNoticed, Target: "h"}},
		{"CommitmentBroken", []core.Event{core.Committed{Action: core.ActionSelf, Target: "self", DeadlineS: 440}}, core.CommitmentBroken{Action: core.ActionSelf, Target: "self", Reason: "deadline"}},
		{"ParamTuned", nil, core.ParamTuned{Param: "notice_thr", From: 0.5, To: 0.55, Reason: "tempo-high"}},
		{"LogTruncated", nil, core.LogTruncated{BytesRemoved: 12, ResumedAtSeq: 5}},
		{"GoalSet", nil, core.GoalSet{ID: "g1", Text: "rest", Provenance: "operator", Mutability: core.GoalMutabilityFixed}},
		{"GoalRetired", []core.Event{core.GoalSet{ID: "g1", Text: "rest", Provenance: "operator", Mutability: core.GoalMutabilityFixed}}, core.GoalRetired{ID: "g1"}},
		{"Remembered", nil, core.Remembered{ID: "m1", Text: "sky", Provenance: "operator"}},
		{"Forgotten", []core.Event{core.Remembered{ID: "m1", Text: "sky", Provenance: "operator"}}, core.Forgotten{ID: "m1"}},
		{"Dreamed", nil, core.Dreamed{Ts: 1, Refs: []core.Ref{{Hash: "h", Seq: 1}}}},
		{"SegmentArchived", nil, core.SegmentArchived{Segment: "seg-1-9.log", FirstSeq: 1, LastSeq: 9, Records: 9}},
		{"BudgetTrip", nil, core.BudgetTrip{WorkMs: 900, BudgetMs: 500}},
		{"Degraded", nil, core.Degraded{Level: 1, Reason: "over-budget"}},
		{"Recovered", nil, core.Recovered{Level: 0}},
		{"Resume", []core.Event{core.Halted{}}, core.Resume{Cause: core.CauseOperator}},
		{"ThinkRequested", nil, core.ThinkRequested{ID: "t-0123456789abcdef", RequestTick: 1, DeadlineMs: 2000, NextDueAwakeS: 300}},
		{"ThinkCompleted", nil, core.ThinkCompleted{ID: "t-0123456789abcdef", Recommendation: core.LLMRecommendationSelf, Confidence: 0.5, Reason: core.LLMReasonOther, Model: "m", PromptSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"}},
		{"ThinkFailed", nil, core.ThinkFailed{ID: "t-0123456789abcdef", Failure: core.LLMFailureHTTP}},
		{"ThinkTimedOut", nil, core.ThinkTimedOut{ID: "t-0123456789abcdef"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pre := reduceAll(cfg, core.NewState(), c.pre)
			with := reduceAll(cfg, pre, []core.Event{c.ev})
			if reflect.DeepEqual(pre, with) {
				t.Fatalf("event %s did not change state (reducer-delta violated)", c.name)
			}
		})
	}
}

func TestTickCanSleepAndWake(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: 1000 * int64(1e9)}})
	if st.Mode != core.ModeAsleep {
		t.Fatalf("expected asleep after huge energy accrual, got %v", st.Mode)
	}
	for i := 0; i < 1000 && st.Mode == core.ModeAsleep; i++ {
		st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 2, Dt: 500 * int64(1e6)}})
	}
	if st.Mode != core.ModeAwake {
		t.Fatalf("expected to wake after restore, got %v", st.Mode)
	}
}

// Fold order is monotone: Degraded only raises the rung, Recovered only lowers
// it, and a Degraded level 4 halts. Out-of-order/duplicate records cannot corrupt
// the ladder or diverge from the live runner.
func TestDegradationFoldMonotone(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Degraded{Level: 2, Reason: "a"},
		core.Degraded{Level: 1, Reason: "dup"},
	})
	if st.DegLevel != 2 {
		t.Fatalf("lower Degraded regressed rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Recovered{Level: 3}})
	if st.DegLevel != 2 {
		t.Fatalf("Recovered raised rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Recovered{Level: 1}})
	if st.DegLevel != 1 {
		t.Fatalf("Recovered did not lower rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, core.NewState(), []core.Event{core.Recovered{Level: 3}})
	if st.DegLevel != 0 {
		t.Fatalf("stray Recovered raised healthy rung: got %d", st.DegLevel)
	}
	st, _, _ = core.Reduce(cfg, core.NewState(), []core.Event{core.Degraded{Level: 4, Reason: "halt"}})
	if st.DegLevel != 4 || st.Mode != core.ModeHalt {
		t.Fatalf("Degraded 4 must halt: level=%d mode=%d", st.DegLevel, st.Mode)
	}
}

// A zero-value State (nil Seen map) must not panic on a novel Perceived event.
func TestZeroStateNovelPerceivedDoesNotPanic(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.State{}, []core.Event{core.Perceived{Source: "inbox", Hash: "h", Size: 1, IsNovel: true}})
	if st.Seen == nil {
		t.Fatal("Seen map not lazily initialized")
	}
}

// Operator Resume lowers the degradation rung so a rung-4 halt cannot be bypassed.
func TestResumeLowersDegradeLevel(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Degraded{Level: 4, Reason: "halt"},
	})
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Resume{Cause: core.CauseOperator}})
	if st.Mode != core.ModeAwake || st.DegLevel != 0 {
		t.Fatalf("resume must wake and clear rung: mode=%d level=%d", st.Mode, st.DegLevel)
	}
}

// Level 3 disables self-tuning: meaningful actions must not accumulate in the
// tuning window while the rung is >= 3.
func TestDegradationLevel3SuppressesTuningAccumulation(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Degraded{Level: 3, Reason: "test"}})
	st.PendingNotice = "novel"
	before := st.TuneActions
	st, _, _ = core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	if st.TuneActions != before {
		t.Fatalf("level 3 must not accumulate TuneActions: %d -> %d", before, st.TuneActions)
	}
}

// The failed-effect halt rule: an orphaned (never ran) failure does not halt; a
// live failure halts and clears any pending forecast.
func TestFailedEffectHaltRule(t *testing.T) {
	cfg := config.Default()
	// An orphaned EffectDone is terminal as well: a torn Halted tail must not
	// leave an organism awake after a missing artifact.
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.EffectDone{ID: "e", OK: false, Reason: core.EffectReasonOrphaned},
	})
	if st.Mode != core.ModeHalt {
		t.Fatal("orphaned EffectDone must halt on replay (torn Halted defense)")
	}
	// Live failure from an AWAKE state with a pending forecast: must halt and clear it.
	st2 := core.NewState()
	st2.PredPending = true
	st2, _, _ = core.Reduce(cfg, st2, []core.Event{
		core.EffectDone{ID: "e2", OK: false, Reason: "disk"},
	})
	if st2.Mode != core.ModeHalt || st2.PredPending {
		t.Fatalf("live failure must halt and clear pending forecast: mode=%d pending=%v", st2.Mode, st2.PredPending)
	}
}

// topItem: among several newly-seen salient items in one tick, the alert is the
// argmax novelty (tie -> oldest), not the last item processed.
func TestTopItemPicksOldestOnTie(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Curiosity.Deficit = 1.0
	out, em, reqs := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "first", IsNovel: true},
		core.Perceived{Hash: "second", IsNovel: true},
		core.Tick{Ts: 1000, Dt: 1},
	})
	_ = em
	if out.LastNoticed != "first" {
		t.Fatalf("topItem tie should pick the oldest (first), got LastNoticed=%q", out.LastNoticed)
	}
	if len(reqs) != 1 || reqs[0].KindName != "noticed" {
		t.Fatalf("expected one noticed effect, got %+v", reqs)
	}
	// The emitted effect must be the one derived from "first": compare against a
	// reduction that only saw "first".
	_, _, solo := core.Reduce(cfg, func() core.State { s := core.NewState(); s.Curiosity.Deficit = 1.0; return s }(), []core.Event{
		core.Perceived{Hash: "first", IsNovel: true},
		core.Tick{Ts: 1000, Dt: 1},
	})
	if len(solo) != 1 || solo[0].ID != reqs[0].ID {
		t.Fatalf("topItem chose the wrong item: got %+v, want id %+v", reqs[0], solo)
	}
	// A batch with no Tick still resolves topItem at the end of Reduce.
	noTick, _, _ := core.Reduce(cfg, func() core.State { s := core.NewState(); s.Curiosity.Deficit = 1.0; return s }(), []core.Event{
		core.Perceived{Hash: "alpha", IsNovel: true},
		core.Perceived{Hash: "beta", IsNovel: true},
	})
	if noTick.LastNoticed != "alpha" {
		t.Fatalf("no-Tick batch should still resolve topItem (oldest), got %q", noTick.LastNoticed)
	}
}

// topItem losers must not be silently dropped: they emit NovelIgnored.
func TestTopItemLosersEmitNovelIgnored(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Curiosity.Deficit = 1.0
	_, em, _ := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "first", IsNovel: true},
		core.Perceived{Hash: "second", IsNovel: true},
		core.Tick{Ts: 1000, Dt: 1},
	})
	ignored := 0
	for _, e := range em {
		if ni, ok := e.(core.NovelIgnored); ok && ni.Hash == "second" {
			ignored++
		}
	}
	if ignored != 1 {
		t.Fatalf("non-picked candidate must emit NovelIgnored once, got %d (emitted=%v)", ignored, em)
	}
}

// A still-pending notice is not overwritten by a later candidate; the later one
// is emitted as NovelIgnored instead.
func TestPendingNoticeNotOverwritten(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Curiosity.Deficit = 1.0
	st.PendingNotice = "old"
	st.LastNoticed = "old"
	out, em, reqs := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "new", IsNovel: true},
		core.Tick{Ts: 1000, Dt: 1},
	})
	if out.LastNoticed != "old" {
		t.Fatalf("pending notice overwritten: LastNoticed=%q", out.LastNoticed)
	}
	ignored := false
	for _, e := range em {
		if ni, ok := e.(core.NovelIgnored); ok && ni.Hash == "new" {
			ignored = true
		}
	}
	if !ignored {
		t.Fatalf("blocked candidate must emit NovelIgnored, got %v", em)
	}
	// The consumed action must be the OLD notice, not the new candidate.
	_, _, solo := core.Reduce(cfg, func() core.State {
		s := core.NewState()
		s.Curiosity.Deficit = 1.0
		s.PendingNotice = "old"
		return s
	}(), []core.Event{core.Tick{Ts: 1000, Dt: 1}})
	if len(reqs) != 1 || len(solo) != 1 || reqs[0].ID != solo[0].ID {
		t.Fatalf("expected action for old notice: reqs=%+v solo=%+v", reqs, solo)
	}
}

// Copy-on-write clone regression: scalar mutations made BEFORE a clone trigger
// (Genesis ids before a novel Perceived; tick counters before an EffectDone) must
// survive, and Reduce must not mutate the caller's state.
func TestReduceCopyOnWriteKeepsScalarsAndPurity(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Curiosity.Deficit = 1.0
	out, _, _ := core.Reduce(cfg, st, []core.Event{
		core.Genesis{OrganismID: "cow", SoftIdentity: "curious"},
		core.Perceived{Hash: "h", IsNovel: true},
	})
	if out.OrganismID != "cow" || out.LastNoticed != "h" {
		t.Fatalf("COW clone lost scalars: %+v", out)
	}
	if len(st.Seen) != 0 || st.OrganismID != "" {
		t.Fatal("Reduce mutated the caller's state")
	}
	// EffectDone after a Tick in the same batch keeps the tick's counters too.
	out2, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
		core.EffectDone{ID: "e", OK: true, Hash: "h"},
	})
	if out2.TickCount != 1 || out2.JournalCount != 1 {
		t.Fatalf("COW clone lost tick scalars: ticks=%d journals=%d", out2.TickCount, out2.JournalCount)
	}
}

// topItem loser assertions: exactly one NovelIgnored (the loser), none for the
// picked item.
func TestTopItemLosersExact(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Curiosity.Deficit = 1.0
	_, em, _ := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "pick", IsNovel: true},
		core.Perceived{Hash: "loser", IsNovel: true},
		core.Tick{Ts: 1000, Dt: 1},
	})
	ignored := map[string]int{}
	for _, e := range em {
		if ni, ok := e.(core.NovelIgnored); ok {
			ignored[ni.Hash]++
		}
	}
	if ignored["loser"] != 1 || ignored["pick"] != 0 {
		t.Fatalf("expected loser ignored once and pick not ignored, got %v", ignored)
	}
}

// Candidates collected before a Halted in the same tick stay visible as
// NovelIgnored (never silently dropped).
func TestTopItemHaltBatchEmitsNovelIgnored(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.Curiosity.Deficit = 1.0
	_, em, _ := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Hash: "cand", IsNovel: true},
		core.Halted{Reason: core.HaltCaps},
		core.Tick{Ts: 1000, Dt: 1},
	})
	ignored := false
	for _, e := range em {
		if ni, ok := e.(core.NovelIgnored); ok && ni.Hash == "cand" {
			ignored = true
		}
	}
	if !ignored {
		t.Fatalf("halt-batch candidate must emit NovelIgnored, got %v", em)
	}
}
