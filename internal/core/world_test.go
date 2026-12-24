package core_test

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/drives"
)

func worldConfig() config.Config {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	return cfg
}

func taskHash(ch byte) string { return strings.Repeat(string(ch), 64) }

func worldGenesis(t *testing.T, cfg config.Config) core.State {
	t.Helper()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "world-org", SoftIdentity: "curious"}})
	return st
}

// noticeWorkspaceTask drives one workspace task through perception and
// deliberation, returning the post-fold state and the emitted effect request.
func noticeWorkspaceTask(t *testing.T, cfg config.Config, st core.State, hash string, ts int64) (core.State, core.EffectRequested) {
	t.Helper()
	next, emitted, effects := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: hash, Size: 32, IsNovel: true},
		core.Tick{Ts: ts, Dt: int64(500 * time.Millisecond)},
	})
	if len(effects) != 1 {
		t.Fatalf("workspace task effects = %+v, want exactly one", effects)
	}
	if len(emitted) > 0 {
		next, _, _ = core.Reduce(cfg, next, emitted)
	}
	return next, effects[0]
}

func completeWorldRequest(cfg config.Config, st core.State, req core.EffectRequested) core.State {
	path := "/w/workspace/requests/" + req.ID + ".json"
	next, emitted, _ := core.Reduce(cfg, st, []core.Event{
		core.EffectPlanned{ID: req.ID, Type: req.Type, Path: path, ContentHash: "plan-hash", TaskHash: req.TaskHash},
		core.EffectDone{ID: req.ID, OK: true, Path: path, Hash: "plan-hash", Reason: "ok", Type: req.Type, TaskHash: req.TaskHash},
	})
	if len(emitted) > 0 {
		next, _, _ = core.Reduce(cfg, next, emitted)
	}
	return next
}

func TestWorldAdapterDisabledPreservesDefaultBehavior(t *testing.T) {
	cfg := config.Default()
	st := worldGenesis(t, cfg)
	next, emitted, effects := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: taskHash('a'), Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	if len(effects) != 1 || effects[0].Type != "write-journal" || effects[0].TaskHash != "" {
		t.Fatalf("disabled world adapter effects = %+v, want ordinary write-journal", effects)
	}
	found := false
	for _, ev := range emitted {
		if er, ok := ev.(core.EffectRequested); ok && er.Type == core.WorldEffectRequest {
			t.Fatalf("disabled world adapter emitted world-request: %+v", er)
		}
		if _, ok := ev.(core.Committed); ok {
			found = true
		}
	}
	if !found {
		t.Fatal("disabled world adapter did not follow the ordinary notice commitment")
	}
	next, _, _ = core.Reduce(cfg, next, emitted)
	if next.World != nil {
		t.Fatalf("disabled world adapter created World state: %+v", next.World)
	}
	// A forged result against an artificially present pending entry is a no-op
	// when the adapter is disabled.
	st2 := next.Clone()
	st2.World = &core.WorldState{Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: taskHash('a')}}}
	got, _, _ := core.Reduce(cfg, st2, []core.Event{core.WorldResult{RequestID: "e-0123456789abcdef", TaskHash: taskHash('a'), OK: true, Code: "done"}})
	if !reflect.DeepEqual(got, st2) {
		t.Fatalf("disabled adapter folded a WorldResult: %+v", got.World)
	}
}

func TestWorldTaskAddressedBypassesSalienceAndRequests(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	// Zero mismatch and zero curiosity: salience = 0, far below NoticeThr.
	st.Curiosity.Deficit = 0
	st.Energy.Deficit = 0.2

	inboxState, inboxEmitted, inboxEffects := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: "inbox", Hash: taskHash('f'), Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	if len(inboxEffects) != 0 {
		t.Fatalf("inbox item at zero salience must not be noticed: %+v", inboxEffects)
	}
	ignored := false
	for _, ev := range inboxEmitted {
		if _, ok := ev.(core.NovelIgnored); ok {
			ignored = true
		}
	}
	if !ignored {
		t.Fatal("low-salience inbox item must be recorded NovelIgnored")
	}
	_ = inboxState

	next, emitted, effects := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: taskHash('a'), Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	if len(effects) != 1 {
		t.Fatalf("workspace task effects = %+v, want one", effects)
	}
	req := effects[0]
	if req.Type != core.WorldEffectRequest || req.KindName != "noticed" || req.TaskHash != taskHash('a') || req.To != "" {
		t.Fatalf("workspace request = %+v", req)
	}
	if !core.ValidEffectID(req.ID) {
		t.Fatalf("workspace request id %q is not a valid effect id", req.ID)
	}
	committed := false
	for _, ev := range emitted {
		if c, ok := ev.(core.Committed); ok && c.Target == taskHash('a') {
			committed = true
		}
	}
	if !committed {
		t.Fatalf("workspace task did not commit a notice: %+v", emitted)
	}
	next, _, _ = core.Reduce(cfg, next, emitted)
	if next.PendingNotice != "" || next.PendingSource != "" || next.PendingFrom != "" {
		t.Fatalf("workspace notice not cleared after deliberation: notice=%q source=%q from=%q",
			next.PendingNotice, next.PendingSource, next.PendingFrom)
	}

	// A repeat of the same hash is never re-noticed, even with the addressed bypass.
	_, _, repeatEffects := core.Reduce(cfg, next, []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: taskHash('a'), Size: 32, IsNovel: true},
		core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)},
	})
	for _, er := range repeatEffects {
		if er.Type == core.WorldEffectRequest {
			t.Fatalf("repeat workspace hash re-noticed: %+v", er)
		}
	}
}

func TestWorldNoticeDroppedOnHaltAndDeadline(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	halted, _, _ := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: taskHash('b'), Size: 32, IsNovel: true},
		core.Halted{Reason: core.HaltCaps},
	})
	if halted.PendingNotice != "" || halted.PendingSource != "" {
		t.Fatalf("halt left pending workspace notice: %q %q", halted.PendingNotice, halted.PendingSource)
	}
	// Expire the commitment deadline while the notice is still pending.
	pend := st.Clone()
	pend.PendingNotice = taskHash('c')
	pend.PendingSource = core.WorldSourceWorkspace
	pend.CommitmentActive = true
	pend.CommitmentAction = core.ActionNoticed
	pend.CommitmentTarget = taskHash('c')
	pend.CommitmentDeadlineS = 0
	expired, _, _ := core.Reduce(cfg, pend, []core.Event{core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)}})
	if expired.PendingNotice != "" || expired.PendingSource != "" {
		t.Fatalf("deadline left pending workspace notice: %q %q", expired.PendingNotice, expired.PendingSource)
	}
	if expired.CommitmentActive {
		t.Fatal("deadline did not break the commitment")
	}
}

func TestWorldRequestDoneTracksPendingAndIgnoresJournalCounters(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	hash := taskHash('a')
	st, req := noticeWorkspaceTask(t, cfg, st, hash, 1000)
	before := st.Clone()
	after := completeWorldRequest(cfg, st, req)
	if !reflect.DeepEqual(st, before) {
		t.Fatal("completing a workspace request mutated the input state")
	}
	if after.World == nil {
		t.Fatal("EffectDone(world-request) did not create World state")
	}
	if after.World.Submitted != 1 || len(after.World.Pending) != 1 {
		t.Fatalf("world state after request = %+v", after.World)
	}
	if after.World.Pending[0] != (core.WorldPending{ID: req.ID, TaskHash: hash}) {
		t.Fatalf("pending request = %+v, want id=%s hash=%s", after.World.Pending[0], req.ID, hash)
	}
	if after.JournalCount != 0 || len(after.JournalRefs) != 0 {
		t.Fatalf("world-request must not count as a journal: count=%d refs=%v", after.JournalCount, after.JournalRefs)
	}
	if after.CommitmentsKept != 1 {
		t.Fatalf("workspace request should keep the notice commitment, kept=%d", after.CommitmentsKept)
	}

	// Duplicate EffectDone (same id) is idempotent: no double submit/pending.
	dup, _, _ := core.Reduce(cfg, after, []core.Event{
		core.EffectDone{ID: req.ID, OK: true, Path: "/p", Hash: "h", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: hash},
	})
	if !reflect.DeepEqual(dup, after) {
		t.Fatalf("duplicate world EffectDone changed state: %+v", dup.World)
	}

	// A world-request completion without a valid task hash still counts as
	// submitted but adds no pending entry that a forged result could match.
	noHash, _, _ := core.Reduce(cfg, worldGenesis(t, cfg), []core.Event{
		core.EffectPlanned{ID: "e-00000000000000aa", Type: core.WorldEffectRequest, Path: "/p", ContentHash: "c"},
		core.EffectDone{ID: "e-00000000000000aa", OK: true, Path: "/p", Hash: "c", Reason: "ok", Type: core.WorldEffectRequest},
	})
	if noHash.World == nil || noHash.World.Submitted != 1 || len(noHash.World.Pending) != 0 {
		t.Fatalf("missing task hash world state = %+v", noHash.World)
	}
}

func TestWorldPendingCapBounded(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	evs := make([]core.Event, 0, 40)
	for i := 0; i < core.WorldPendingCap+4; i++ {
		id := fmt.Sprintf("e-%016x", i+1)
		evs = append(evs,
			core.EffectPlanned{ID: id, Type: core.WorldEffectRequest, Path: "/p", ContentHash: "c", TaskHash: taskHash('a')},
			core.EffectDone{ID: id, OK: true, Path: "/p", Hash: "c", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: taskHash('a')},
		)
	}
	// Give each request a distinct valid task hash so ids are unique anyway.
	next, _, _ := core.Reduce(cfg, st, evs)
	if next.World == nil || next.World.Submitted != uint64(len(evs)/2) {
		t.Fatalf("submitted = %+v", next.World)
	}
	if len(next.World.Pending) != core.WorldPendingCap {
		t.Fatalf("pending len = %d, want cap %d", len(next.World.Pending), core.WorldPendingCap)
	}
	wantFirst := fmt.Sprintf("e-%016x", 5)
	if next.World.Pending[0].ID != wantFirst {
		t.Fatalf("oldest pending = %s, want %s", next.World.Pending[0].ID, wantFirst)
	}
	if !core.ValidWorld(next.World) {
		t.Fatalf("capped world state invalid: %+v", next.World)
	}
}

func TestWorldResultMatchesPendingAndAdjustsDrive(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	st.Curiosity.Deficit = 0.5
	id := "e-0123456789abcdef"
	hash := taskHash('d')
	st.World = &core.WorldState{Pending: []core.WorldPending{{ID: id, TaskHash: hash}}}
	before := st.Clone()

	ok, _, _ := core.Reduce(cfg, st, []core.Event{core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}})
	if !reflect.DeepEqual(st, before) {
		t.Fatal("WorldResult mutated input state")
	}
	if ok.World == nil || ok.World.Results != 1 || ok.World.OK != 1 || ok.World.Failed != 0 ||
		ok.World.LastResultCode != "done" || len(ok.World.Pending) != 0 {
		t.Fatalf("matched OK result state = %+v", ok.World)
	}
	wantCuriosity := drives.SatisfyCuriosity(0.5, 0.1)
	if math.Abs(ok.Curiosity.Deficit-wantCuriosity) > 1e-12 {
		t.Fatalf("OK result curiosity = %v, want %v", ok.Curiosity.Deficit, wantCuriosity)
	}

	failedSt := st.Clone()
	failedSt.Curiosity.Deficit = 0.98
	failed, _, _ := core.Reduce(cfg, failedSt, []core.Event{core.WorldResult{RequestID: id, TaskHash: hash, OK: false, Code: "busy"}})
	if failed.World == nil || failed.World.Results != 1 || failed.World.Failed != 1 || failed.World.OK != 0 ||
		failed.World.LastResultCode != "busy" || len(failed.World.Pending) != 0 {
		t.Fatalf("matched failed result state = %+v", failed.World)
	}
	if failed.Curiosity.Deficit != 1 {
		t.Fatalf("failed result curiosity = %v, want clamped 1", failed.Curiosity.Deficit)
	}

	failedLow := st.Clone()
	failedLow.Curiosity.Deficit = 0.5
	low, _, _ := core.Reduce(cfg, failedLow, []core.Event{core.WorldResult{RequestID: id, TaskHash: hash, OK: false, Code: "busy"}})
	if math.Abs(low.Curiosity.Deficit-0.55) > 1e-12 {
		t.Fatalf("failed result curiosity = %v, want 0.55", low.Curiosity.Deficit)
	}
}

func TestWorldResultUnmatchedAndInvalidAreNoOps(t *testing.T) {
	cfg := worldConfig()
	id := "e-0123456789abcdef"
	hash := taskHash('d')
	base := worldGenesis(t, cfg)
	base.World = &core.WorldState{
		Submitted: 1,
		Pending:   []core.WorldPending{{ID: id, TaskHash: hash}},
	}
	halted, _, _ := core.Reduce(cfg, base, []core.Event{core.Halted{Reason: core.HaltCaps}})
	dead, _, _ := core.Reduce(cfg, base, []core.Event{core.Dead{Ts: 1, Reason: core.HaltSignal}})
	noPending := base.Clone()
	noPending.World = &core.WorldState{Submitted: 1}

	cases := []struct {
		name string
		cfg  config.Config
		st   core.State
		ev   core.Event
	}{
		{"wrong id", cfg, base, core.WorldResult{RequestID: "e-0000000000000000", TaskHash: hash, OK: true, Code: "done"}},
		{"wrong hash", cfg, base, core.WorldResult{RequestID: id, TaskHash: taskHash('e'), OK: true, Code: "done"}},
		{"invalid code upper", cfg, base, core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "Done"}},
		{"invalid code empty", cfg, base, core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: ""}},
		{"invalid code long", cfg, base, core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: strings.Repeat("a", 33)}},
		{"invalid request id", cfg, base, core.WorldResult{RequestID: "not-an-id", TaskHash: hash, OK: true, Code: "done"}},
		{"invalid hash", cfg, base, core.WorldResult{RequestID: id, TaskHash: "short", OK: true, Code: "done"}},
		{"disabled adapter", config.Default(), base, core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}},
		{"halted", cfg, halted, core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}},
		{"dead", cfg, dead, core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}},
		{"no pending", cfg, noPending, core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stBefore := tc.st.Clone()
			got, emitted, effects := core.Reduce(tc.cfg, tc.st, []core.Event{tc.ev})
			if !reflect.DeepEqual(got, stBefore) {
				t.Fatalf("result %+v changed state: world=%+v", tc.ev, got.World)
			}
			if len(emitted) != 0 || len(effects) != 0 {
				t.Fatalf("no-op result emitted=%+v effects=%+v", emitted, effects)
			}
		})
	}

	// A duplicate result after the pending entry was consumed is a no-op.
	matched, _, _ := core.Reduce(cfg, base, []core.Event{core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}})
	dup, _, _ := core.Reduce(cfg, matched, []core.Event{core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}})
	if !reflect.DeepEqual(dup, matched) {
		t.Fatalf("duplicate WorldResult changed state: %+v", dup.World)
	}
}

func TestWorldQueuedTaskSurvivesPendingNotice(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	inboxHash := taskHash('f')
	wsHash := taskHash('a')
	st.PendingNotice = inboxHash

	next, _, effects := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: wsHash, Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	if len(effects) != 1 || effects[0].Type != "write-journal" {
		t.Fatalf("first batch effects = %+v, want pending inbox write-journal", effects)
	}
	// The queued task stays queued (not promoted in the same batch): the Tick
	// already deliberated the pending inbox notice, and the next Tick's normal
	// path promotes the queued task after its commitment slot is free.
	if next.World == nil || len(next.World.Queued) != 1 || next.World.Queued[0] != wsHash || next.PendingNotice != "" || next.PendingSource != "" {
		t.Fatalf("after first batch: world=%+v pending=%q source=%q, want queued [%s] and no pending notice", next.World, next.PendingNotice, next.PendingSource, wsHash)
	}
	next2, emitted2, effects2 := core.Reduce(cfg, next, []core.Event{core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)}})
	if len(effects2) != 1 || effects2[0].Type != core.WorldEffectRequest || effects2[0].TaskHash != wsHash {
		t.Fatalf("second batch effects = %+v, want world-request for queued task", effects2)
	}
	found := false
	for _, ev := range emitted2 {
		if er, ok := ev.(core.EffectRequested); ok && er.Type == core.WorldEffectRequest && er.TaskHash == wsHash {
			found = true
		}
	}
	if !found {
		t.Fatalf("second batch did not emit world-request: %+v", emitted2)
	}
	if next2.PendingNotice != "" || next2.PendingSource != "" {
		t.Fatalf("deliberated queued task left pending state: %q %q", next2.PendingNotice, next2.PendingSource)
	}
}

func TestWorldAddressedTaskWinsSameBatchNoticeSlot(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	inboxHash := taskHash('f')
	wsHash := taskHash('a')
	_, emitted, effects := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: "inbox", Hash: inboxHash, Size: 32, IsNovel: true},
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: wsHash, Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	if len(effects) != 1 || effects[0].Type != core.WorldEffectRequest || effects[0].TaskHash != wsHash {
		t.Fatalf("same-batch effects = %+v, want addressed workspace request", effects)
	}
	ignoredInbox, committedWS := false, false
	for _, ev := range emitted {
		if ni, ok := ev.(core.NovelIgnored); ok && ni.Hash == inboxHash {
			ignoredInbox = true
		}
		if c, ok := ev.(core.Committed); ok && c.Target == wsHash {
			committedWS = true
		}
	}
	if !ignoredInbox || !committedWS {
		t.Fatalf("same-batch emitted: ignoredInbox=%v committedWS=%v events=%+v", ignoredInbox, committedWS, emitted)
	}
}

func TestWorldQueueBoundAndHaltRequeue(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	st.PendingNotice = taskHash('z')
	evs := make([]core.Event, 0, core.WorldQueuedCap+1)
	for i := 1; i <= core.WorldQueuedCap+1; i++ {
		evs = append(evs, core.Perceived{Source: core.WorldSourceWorkspace, Hash: fmt.Sprintf("%064x", i), Size: 10, IsNovel: true})
	}
	next, emitted, _ := core.Reduce(cfg, st, evs)
	if next.World == nil || len(next.World.Queued) != core.WorldQueuedCap {
		t.Fatalf("queued len = %d, want cap %d", len(next.World.Queued), core.WorldQueuedCap)
	}
	if !core.ValidWorld(next.World) {
		t.Fatalf("queued world state invalid: %+v", next.World)
	}
	overflow := false
	for _, ev := range emitted {
		if ni, ok := ev.(core.NovelIgnored); ok && ni.Hash == fmt.Sprintf("%064x", core.WorldQueuedCap+1) {
			overflow = true
		}
	}
	if !overflow {
		t.Fatalf("queue overflow not surfaced as NovelIgnored: %+v", emitted)
	}

	// A pending addressed task is re-queued on halt and promoted after Resume+Tick.
	wsHash := taskHash('b')
	pend := worldGenesis(t, cfg)
	pend.PendingNotice = wsHash
	pend.PendingSource = core.WorldSourceWorkspace
	halted, _, _ := core.Reduce(cfg, pend, []core.Event{core.Halted{Reason: core.HaltCaps}})
	if halted.Mode != core.ModeHalt || halted.PendingNotice != "" || halted.PendingSource != "" {
		t.Fatalf("halt left pending notice: mode=%v notice=%q source=%q", halted.Mode, halted.PendingNotice, halted.PendingSource)
	}
	if halted.World == nil || len(halted.World.Queued) != 1 || halted.World.Queued[0] != wsHash {
		t.Fatalf("halt did not re-queue addressed task: %+v", halted.World)
	}
	_, _, resumedEffects := core.Reduce(cfg, halted, []core.Event{
		core.Resume{Cause: core.CauseOperator},
		core.Tick{Ts: 2000, Dt: int64(500 * time.Millisecond)},
	})
	if len(resumedEffects) != 1 || resumedEffects[0].Type != core.WorldEffectRequest || resumedEffects[0].TaskHash != wsHash {
		t.Fatalf("resume effects = %+v, want queued world-request", resumedEffects)
	}
}

func TestWorldHTTPAdapterAddressedSourceAndResultFold(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterHTTP
	st := worldGenesis(t, cfg)
	// HTTP task perceived: addressed, queued, promoted, deliberated to async world-request.
	next, emitted, effects := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: core.WorldSourceHTTP, Hash: taskHash('a'), Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	if len(effects) != 1 || effects[0].Type != core.WorldEffectRequest || effects[0].Delivery != core.DeliveryAsync ||
		effects[0].TaskHash != taskHash('a') {
		t.Fatalf("http task effects = %+v, want async world-request", effects)
	}
	for _, ev := range emitted {
		if c, ok := ev.(core.Committed); ok && c.Action == core.ActionNoticed && c.Target == taskHash('a') {
			goto committed
		}
	}
	t.Fatalf("http task not committed: %+v", emitted)
committed:
	next, _, _ = core.Reduce(cfg, next, emitted)
	if next.PendingNotice != "" || next.PendingSource != "" {
		t.Fatalf("http notice left pending: %q %q", next.PendingNotice, next.PendingSource)
	}
	// A workspace-source task under an http adapter is NOT addressed (no adapter match).
	wsNext, wsEmitted, wsEffects := core.Reduce(cfg, st.Clone(), []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: taskHash('b'), Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	})
	for _, er := range wsEffects {
		if er.Type == core.WorldEffectRequest {
			t.Fatalf("workspace task addressed under http adapter: %+v", er)
		}
	}
	if wsNext.World != nil && len(wsNext.World.Queued) != 0 {
		t.Fatalf("workspace task queued under http adapter: %+v", wsNext.World)
	}
	_ = wsEmitted

	// Matched result folds under the http adapter.
	id := "e-0123456789abcdef"
	stResult := worldGenesis(t, cfg)
	stResult.World = &core.WorldState{Pending: []core.WorldPending{{ID: id, TaskHash: taskHash('a')}}}
	folded, _, _ := core.Reduce(cfg, stResult, []core.Event{core.WorldResult{RequestID: id, TaskHash: taskHash('a'), OK: true, Code: "done"}})
	if folded.World == nil || folded.World.Results != 1 || folded.World.OK != 1 || len(folded.World.Pending) != 0 ||
		folded.World.LastResultCode != "done" {
		t.Fatalf("http WorldResult fold = %+v", folded.World)
	}
}

func TestWorldStateCloneJSONAndValidation(t *testing.T) {
	st := worldGenesis(t, worldConfig())
	st.World = &core.WorldState{
		Submitted:      2,
		Results:        1,
		OK:             1,
		LastResultCode: "done",
		Pending:        []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: taskHash('a')}},
		Queued:         []string{taskHash('b'), taskHash('c')},
	}
	clone := st.Clone()
	if clone.World == nil || clone.World == st.World {
		t.Fatal("Clone did not deep-copy World")
	}
	clone.World.Pending[0].ID = "e-1111111111111111"
	clone.World.Queued[0] = taskHash('d')
	if st.World.Pending[0].ID != "e-0123456789abcdef" || st.World.Queued[0] != taskHash('b') {
		t.Fatal("mutating cloned World collections mutated original")
	}

	b, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var out core.State
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.World, st.World) {
		t.Fatalf("World JSON roundtrip mismatch: %+v vs %+v", out.World, st.World)
	}
	plain, err := json.Marshal(worldGenesis(t, worldConfig()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), `"world"`) {
		t.Fatalf("nil World must be omitted from JSON: %s", plain)
	}

	cases := []struct {
		name string
		w    *core.WorldState
		ok   bool
	}{
		{"nil", nil, true},
		{"empty", &core.WorldState{}, true},
		{"valid", st.World, true},
		{"duplicate pending id", &core.WorldState{Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: taskHash('a')}, {ID: "e-0123456789abcdef", TaskHash: taskHash('b')}}}, false},
		{"bad pending id", &core.WorldState{Pending: []core.WorldPending{{ID: "bad", TaskHash: taskHash('a')}}}, false},
		{"bad pending hash", &core.WorldState{Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: "bad"}}}, false},
		{"too many pending", &core.WorldState{Pending: func() []core.WorldPending {
			p := make([]core.WorldPending, core.WorldPendingCap+1)
			for i := range p {
				p[i] = core.WorldPending{ID: fmt.Sprintf("e-%016x", i+1), TaskHash: taskHash('a')}
			}
			return p
		}()}, false},
		{"bad result code", &core.WorldState{LastResultCode: "Bad"}, false},
		{"bad queued hash", &core.WorldState{Queued: []string{"bad"}}, false},
		{"duplicate queued hash", &core.WorldState{Queued: []string{taskHash('a'), taskHash('a')}}, false},
		{"queued duplicates pending hash", &core.WorldState{
			Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: taskHash('a')}},
			Queued:  []string{taskHash('a')},
		}, false},
		{"too many queued", &core.WorldState{Queued: func() []string {
			q := make([]string, core.WorldQueuedCap+1)
			for i := range q {
				q[i] = fmt.Sprintf("%064x", i+1)
			}
			return q
		}()}, false},
	}
	for _, tc := range cases {
		if got := core.ValidWorld(tc.w); got != tc.ok {
			t.Fatalf("ValidWorld(%s) = %v, want %v", tc.name, got, tc.ok)
		}
	}
}

func TestWorldValidators(t *testing.T) {
	if !core.ValidEffectID("e-0123456789abcdef") || core.ValidEffectID("e-0123456789abcde") ||
		core.ValidEffectID("e-0123456789ABCDEF") || core.ValidEffectID("t-0123456789abcdef") {
		t.Fatal("ValidEffectID matrix failed")
	}
	if !core.ValidTaskHash(taskHash('a')) || core.ValidTaskHash(strings.Repeat("A", 64)) ||
		core.ValidTaskHash(strings.Repeat("a", 63)) {
		t.Fatal("ValidTaskHash matrix failed")
	}
	good := []string{"a", "done", "busy", "retry_1", "x-y", "a1234567890123456789012345678901"}
	for _, c := range good {
		if !core.ValidWorldResultCode(c) {
			t.Fatalf("ValidWorldResultCode(%q) = false, want true", c)
		}
	}
	bad := []string{"", "A", "1abc", "-a", "a b", "a.b", strings.Repeat("a", 33)}
	for _, c := range bad {
		if core.ValidWorldResultCode(c) {
			t.Fatalf("ValidWorldResultCode(%q) = true, want false", c)
		}
	}
}

func TestWorldReplayEqualityAndReducerDelta(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	st.Curiosity.Deficit = 0.5
	id := "e-0123456789abcdef"
	hash := taskHash('a')
	st.World = &core.WorldState{Pending: []core.WorldPending{{ID: id, TaskHash: hash}}}

	evs := []core.Event{
		core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"},
		core.WorldResult{RequestID: "e-0000000000000000", TaskHash: hash, OK: true, Code: "done"},
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: taskHash('b'), Size: 20, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
		core.HabitatAction{Action: 99},
	}
	all, _, _ := core.Reduce(cfg, st, evs)
	step := st
	for _, ev := range evs {
		next, emitted, _ := core.Reduce(cfg, step, []core.Event{ev})
		if len(emitted) > 0 {
			next, _, _ = core.Reduce(cfg, next, emitted)
		}
		step = next
	}
	if !reflect.DeepEqual(all.World, step.World) {
		t.Fatalf("batched vs stepped world state diverged:\nall=%+v\nstep=%+v", all.World, step.World)
	}
	if all.World == nil || all.World.Results != 1 || all.World.OK != 1 {
		t.Fatalf("batched world state = %+v", all.World)
	}

	// Reducer-delta: a matched result changes state; an unmatched one does not.
	matched, _, _ := core.Reduce(cfg, st, []core.Event{core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}})
	if reflect.DeepEqual(matched, st) {
		t.Fatal("matched WorldResult was a state no-op (reducer-delta violated)")
	}
	unmatched, _, _ := core.Reduce(cfg, st, []core.Event{core.WorldResult{RequestID: "e-0000000000000000", TaskHash: hash, OK: true, Code: "done"}})
	if !reflect.DeepEqual(unmatched, st) {
		t.Fatal("unmatched WorldResult changed state")
	}
}

// Two addressed world tasks sensed in one poll batch: only the first is
// promoted and requested; the second must stay queued (no second/orphan
// Committed record) and be promoted on the next quiet Tick after the first
// commitment resolves.
func TestWorldTwoTasksOneBatchSingleCommitment(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	h1 := taskHash('a')
	h2 := taskHash('b')
	inputs := []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: h1, Size: 32, IsNovel: true},
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: h2, Size: 32, IsNovel: true},
		core.Tick{Ts: 1000, Dt: int64(500 * time.Millisecond)},
	}
	next, em, effs := core.Reduce(cfg, st, inputs)
	if len(effs) != 1 || effs[0].Type != core.WorldEffectRequest || effs[0].TaskHash != h1 {
		t.Fatalf("batch effects = %+v, want single world-request for h1", effs)
	}
	committed := 0
	for _, ev := range em {
		if c, ok := ev.(core.Committed); ok && c.Action == core.ActionNoticed {
			committed++
			if c.Target != h1 {
				t.Fatalf("unexpected Committed target: %+v", c)
			}
		}
	}
	if committed != 1 {
		t.Fatalf("batch emitted %d noticed Committed records, want exactly 1: %+v", committed, em)
	}
	folded, _, _ := core.Reduce(cfg, next, em)
	if folded.PendingNotice != "" || folded.PendingSource != "" {
		t.Fatalf("after fold: pending=%q source=%q, want empty (h2 not promoted yet)", folded.PendingNotice, folded.PendingSource)
	}
	// Full-log replay of inputs + emitted records in one Reduce call must match
	// the live fold exactly (the emitted-only fold in Session.Preview must not
	// promote h2 either).
	log := append(append([]core.Event{}, inputs...), em...)
	replayed, _, _ := core.Reduce(cfg, st, log)
	if !reflect.DeepEqual(replayed, folded) {
		t.Fatalf("full-log replay diverged from live fold:\nreplay world=%+v pending=%q source=%q commit=%v target=%q\nlive world=%+v pending=%q source=%q commit=%v target=%q",
			replayed.World, replayed.PendingNotice, replayed.PendingSource, replayed.CommitmentActive, replayed.CommitmentTarget,
			folded.World, folded.PendingNotice, folded.PendingSource, folded.CommitmentActive, folded.CommitmentTarget)
	}
	if folded.World == nil || len(folded.World.Queued) != 1 || folded.World.Queued[0] != h2 {
		t.Fatalf("after fold queued = %+v, want [h2]", folded.World)
	}
	if !folded.CommitmentActive || folded.CommitmentTarget != h1 {
		t.Fatalf("after fold commitment = active %v target %q, want active h1", folded.CommitmentActive, folded.CommitmentTarget)
	}

	// Complete the h1 request -> CommitmentKept for h1, slot freed.
	done1 := core.EffectDone{ID: effs[0].ID, OK: true, Path: "/w/requests/" + effs[0].ID + ".json", Hash: "h", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: h1}
	afterDone, emDone, _ := core.Reduce(cfg, folded, []core.Event{done1})
	kept := 0
	for _, ev := range emDone {
		if k, ok := ev.(core.CommitmentKept); ok && k.Target == h1 {
			kept++
		}
	}
	if kept != 1 || afterDone.CommitmentsKept != 1 || afterDone.CommitmentsBroken != 0 {
		t.Fatalf("h1 completion: kept=%d state kept=%d broken=%d em=%+v", kept, afterDone.CommitmentsKept, afterDone.CommitmentsBroken, emDone)
	}
	afterDone, _, _ = core.Reduce(cfg, afterDone, emDone)
	if afterDone.CommitmentActive {
		t.Fatalf("commitment still active after h1 done: %+v", afterDone.CommitmentTarget)
	}

	// Next Tick promotes h2 and requests it.
	next2, em2, effs2 := core.Reduce(cfg, afterDone, []core.Event{core.Tick{Ts: 1500, Dt: int64(500 * time.Millisecond)}})
	if len(effs2) != 1 || effs2[0].Type != core.WorldEffectRequest || effs2[0].TaskHash != h2 {
		t.Fatalf("second tick effects = %+v, want world-request for h2", effs2)
	}
	committed2 := 0
	for _, ev := range em2 {
		if c, ok := ev.(core.Committed); ok && c.Action == core.ActionNoticed && c.Target == h2 {
			committed2++
		}
	}
	if committed2 != 1 {
		t.Fatalf("second tick emitted %d Committed(h2), want 1: %+v", committed2, em2)
	}
	folded2, _, _ := core.Reduce(cfg, next2, em2)
	if folded2.CommitmentActive != true || folded2.CommitmentTarget != h2 || folded2.PendingNotice != "" {
		t.Fatalf("after h2 promotion: commitment active=%v target=%q pending=%q", folded2.CommitmentActive, folded2.CommitmentTarget, folded2.PendingNotice)
	}

	// Complete h2 -> CommitmentKept for h2 as well.
	done2 := core.EffectDone{ID: effs2[0].ID, OK: true, Path: "/w/requests/" + effs2[0].ID + ".json", Hash: "h", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: h2}
	final, emFinal, _ := core.Reduce(cfg, folded2, []core.Event{done2})
	kept2 := 0
	for _, ev := range emFinal {
		if k, ok := ev.(core.CommitmentKept); ok && k.Target == h2 {
			kept2++
		}
	}
	if kept2 != 1 || final.CommitmentsKept != 2 || final.CommitmentsBroken != 0 {
		t.Fatalf("h2 completion: kept=%d state kept=%d broken=%d em=%+v", kept2, final.CommitmentsKept, final.CommitmentsBroken, emFinal)
	}
}

// A forged/out-of-order world-request EffectDone for a task hash still sitting
// in the addressed queue must not leave both a pending entry and a queued copy
// for the same task (WorldState invariant); the queued copy is dropped.
func TestWorldRequestDoneDropsQueuedDuplicate(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	h := taskHash('a')
	evs := []core.Event{
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: h, Size: 32, IsNovel: true},
		core.EffectDone{ID: "e-0000000000000005", OK: true, Path: "/w/workspace/requests/e-0000000000000005.json", Hash: "wh", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: h},
	}
	out, _, _ := core.Reduce(cfg, st, evs)
	if out.World == nil || !core.ValidWorld(out.World) {
		t.Fatalf("world state invalid after out-of-order EffectDone: %+v", out.World)
	}
	if len(out.World.Pending) != 1 || out.World.Pending[0].TaskHash != h {
		t.Fatalf("pending = %+v, want single entry for task hash", out.World.Pending)
	}
	if len(out.World.Queued) != 0 {
		t.Fatalf("queued = %+v, want queued copy dropped after request completion", out.World.Queued)
	}
	if out.World.Submitted != 1 {
		t.Fatalf("submitted = %d, want 1", out.World.Submitted)
	}
}

// A Perceived for a task hash already tracked in Pending (e.g. a forged or
// out-of-order completion earlier in the batch) is not queued again: pending
// and queued must stay disjoint.
func TestWorldPendingHashNotQueuedAgain(t *testing.T) {
	cfg := worldConfig()
	st := worldGenesis(t, cfg)
	h := taskHash('a')
	evs := []core.Event{
		core.EffectDone{ID: "e-000000000000007f", OK: true, Path: "/w/workspace/requests/e-000000000000007f.json", Hash: "wh", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: h},
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: h, Size: 32, IsNovel: true},
	}
	out, em, _ := core.Reduce(cfg, st, evs)
	if out.World == nil || !core.ValidWorld(out.World) {
		t.Fatalf("world state invalid after pending-then-perceived: %+v", out.World)
	}
	if len(out.World.Pending) != 1 || len(out.World.Queued) != 0 {
		t.Fatalf("world = %+v, want pending only (no queued duplicate)", out.World)
	}
	ignored := false
	for _, ev := range em {
		if ni, ok := ev.(core.NovelIgnored); ok && ni.Hash == h {
			ignored = true
		}
	}
	if !ignored {
		t.Fatalf("already-pending task not surfaced NovelIgnored: %+v", em)
	}
}
