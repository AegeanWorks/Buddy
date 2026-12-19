package run

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/store"
	"buddy/internal/shell/think"
)

type thinkFunc func(context.Context, []byte) think.Result

func (f thinkFunc) Think(ctx context.Context, prompt []byte) think.Result { return f(ctx, prompt) }

type thinkHarness struct {
	root  string
	world string
	cfg   config.Config
	st    *store.Store
	sess  *session.Session
	clk   *clock.Fake
	r     *Runner
}

func newThinkHarness(t *testing.T, cfg config.Config) *thinkHarness {
	t.Helper()
	root := t.TempDir()
	world := filepath.Join(root, "world")
	for _, d := range []string{"inbox", "notes", "journal", "quarantine"} {
		if err := os.MkdirAll(filepath.Join(world, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s, _, err := store.Open(filepath.Join(root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	g := core.Genesis{OrganismID: "think-run", SoftIdentity: "curious"}
	if err := s.AppendGroup([]core.Event{g}, nil, true); err != nil {
		t.Fatal(err)
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{g})
	sess := session.New(cfg, st)
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	r := New(cfg, sess, s, world, clk)
	r.SetInterval(10 * time.Second)
	t.Cleanup(func() { _ = s.Close() })
	return &thinkHarness{root: root, world: world, cfg: cfg, st: s, sess: sess, clk: clk, r: r}
}

func thinkRunCfg() config.Config {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	return cfg
}

func (h *thinkHarness) tickAfter(d time.Duration) error {
	h.clk.Advance(d)
	return h.r.Tick(h.clk.Now())
}

func (h *thinkHarness) waitFor(t *testing.T, cond func(core.State) bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := h.r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("wait tick: %v", err)
		}
		if cond(h.sess.St) {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("condition not reached; LLM=%+v", h.sess.St.LLM)
}

func completedThinkResult(prompt []byte) think.Result {
	return think.Result{
		OK:             true,
		Recommendation: core.LLMRecommendationSelf,
		Confidence:     0.75,
		Reason:         core.LLMReasonIdleAlignment,
		Model:          "fake-model",
		PromptSHA256:   think.PromptDigest(prompt),
		InputTokens:    11,
		OutputTokens:   4,
		DurationMs:     7,
	}
}

func (h *thinkHarness) replayEqualsLive(t *testing.T) {
	t.Helper()
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		evs = append(evs, rec.Event)
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatal("live state != full log replay after think lifecycle")
	}
}

func TestThinkRequestedCompletesAsyncAndReplays(t *testing.T) {
	cfg := thinkRunCfg()
	h := newThinkHarness(t, cfg)
	started := make(chan []byte, 1)
	release := make(chan struct{})
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		select {
		case started <- append([]byte(nil), prompt...):
		default:
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return completedThinkResult(prompt)
	}))

	start := time.Now()
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatalf("first tick: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("tick blocked on slow thinker: %s", elapsed)
	}
	var prompt []byte
	select {
	case prompt = <-started:
	case <-time.After(time.Second):
		t.Fatal("thinker was not called")
	}
	if len(prompt) == 0 {
		t.Fatal("empty prompt")
	}
	if h.sess.St.LLM == nil || !h.sess.St.LLM.Pending || h.sess.St.LLM.Requests != 1 {
		t.Fatalf("pending state = %+v", h.sess.St.LLM)
	}
	// A tick while pending must neither block nor arm a second request.
	if err := h.tickAfter(100 * time.Millisecond); err != nil {
		t.Fatalf("pending tick: %v", err)
	}
	if h.sess.St.LLM.Requests != 1 {
		t.Fatalf("second request armed while pending: %+v", h.sess.St.LLM)
	}
	close(release)
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Completed == 1
	})
	llm := h.sess.St.LLM
	if llm.Pending || llm.LastRecommendation != core.LLMRecommendationSelf || llm.LastConfidence != 0.75 ||
		llm.LastReason != core.LLMReasonIdleAlignment || llm.LastModel != "fake-model" ||
		llm.LastPromptSHA256 != think.PromptDigest(prompt) || llm.LastInputTokens != 11 ||
		llm.LastOutputTokens != 4 || llm.LastDurationMs != 7 {
		t.Fatalf("completed state = %+v", llm)
	}
	if h.sess.St.Mode != core.ModeAwake {
		t.Fatalf("advisory think changed mode: %v", h.sess.St.Mode)
	}
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
}

func TestThinkFailureIsSoftAndNeverHalts(t *testing.T) {
	cfg := thinkRunCfg()
	h := newThinkHarness(t, cfg)
	started := make(chan struct{}, 1)
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		started <- struct{}{}
		return think.Result{Failure: core.LLMFailureHTTP, Model: "fake-model", PromptSHA256: think.PromptDigest(prompt)}
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("thinker was not called")
	}
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Failed == 1
	})
	if h.sess.St.Mode != core.ModeAwake || h.sess.St.LLM.Pending {
		t.Fatalf("soft failure state: mode=%v llm=%+v", h.sess.St.Mode, h.sess.St.LLM)
	}
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
}

func TestThinkTimeoutAndLateResultIgnored(t *testing.T) {
	cfg := thinkRunCfg()
	h := newThinkHarness(t, cfg)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		started <- struct{}{}
		<-release // deliberately ignore ctx: simulate a late completed response
		return completedThinkResult(prompt)
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("thinker was not called")
	}
	// Advance past the request deadline (first tick Ts + 1000ms).
	if err := h.tickAfter(2 * time.Second); err != nil {
		t.Fatal(err)
	}
	if h.sess.St.LLM == nil || h.sess.St.LLM.Pending || h.sess.St.LLM.Timeouts != 1 {
		t.Fatalf("timeout state = %+v", h.sess.St.LLM)
	}
	close(release)
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Ignored == 1
	})
	if h.sess.St.LLM.Completed != 0 || h.sess.St.LLM.Requests != 1 || h.sess.St.LLM.Timeouts != 1 {
		t.Fatalf("late completion accounting = %+v", h.sess.St.LLM)
	}
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
}

func TestThinkSettleCancelsAndLogsFailure(t *testing.T) {
	cfg := thinkRunCfg()
	cfg.LLMTimeoutMs = 30000 // long timeout; SettleAsync must cancel promptly
	h := newThinkHarness(t, cfg)
	started := make(chan struct{}, 1)
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		started <- struct{}{}
		<-ctx.Done()
		return think.Result{Failure: core.LLMFailureCanceled, Model: "fake-model", PromptSHA256: think.PromptDigest(prompt)}
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("thinker was not called")
	}
	start := time.Now()
	if err := h.r.SettleAsync(h.clk.Now()); err != nil {
		t.Fatalf("SettleAsync: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("SettleAsync waited for long timeout instead of cancelling: %s", elapsed)
	}
	if h.sess.St.Mode != core.ModeAwake || h.sess.St.LLM == nil || h.sess.St.LLM.Pending ||
		h.sess.St.LLM.Failed != 1 {
		t.Fatalf("settled state = %+v", h.sess.St.LLM)
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	var last core.Event
	for _, r := range recs {
		if f, ok := r.Event.(core.ThinkFailed); ok && f.Failure == core.LLMFailureCanceled {
			last = r.Event
		}
	}
	if last == nil {
		t.Fatal("settle did not record ThinkFailed{canceled}")
	}
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
}

func TestThinkHaltDropsPostTerminalCompletion(t *testing.T) {
	cfg := thinkRunCfg()
	h := newThinkHarness(t, cfg)
	started := make(chan struct{}, 1)
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		started <- struct{}{}
		<-ctx.Done()
		return think.Result{OK: true, Recommendation: core.LLMRecommendationSelf, Confidence: 0.5, Reason: core.LLMReasonOther, Model: "fake-model", PromptSHA256: think.PromptDigest(prompt)}
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("thinker was not called")
	}
	if err := h.r.halt(core.HaltVeto, "test halt", h.clk.Now()); err == nil {
		t.Fatal("halt should return the terminal error")
	}
	if err := h.r.SettleAsync(h.clk.Now()); err != nil {
		t.Fatalf("settle after halt: %v", err)
	}
	if h.sess.St.Mode != core.ModeHalt || h.sess.St.LLM == nil || h.sess.St.LLM.Pending {
		t.Fatalf("halted state = %+v", h.sess.St.LLM)
	}
	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	haltIdx := -1
	for i, r := range recs {
		if _, ok := r.Event.(core.Halted); ok {
			haltIdx = i
		}
	}
	if haltIdx < 0 {
		t.Fatal("missing Halted record")
	}
	for i := haltIdx + 1; i < len(recs); i++ {
		switch recs[i].Event.(type) {
		case core.ThinkCompleted, core.ThinkFailed:
			t.Fatalf("post-halt think result appended at %d: %T", i, recs[i].Event)
		}
	}
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
}

func TestThinkAppendFailureLaunchesNoRequest(t *testing.T) {
	cfg := thinkRunCfg()
	h := newThinkHarness(t, cfg)
	var calls atomic.Int32
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		calls.Add(1)
		return completedThinkResult(prompt)
	}))
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := h.tickAfter(10 * time.Second); err == nil {
		t.Fatal("tick should fail when append fails")
	}
	time.Sleep(20 * time.Millisecond)
	if got := calls.Load(); got != 0 {
		t.Fatalf("thinker called %d times despite failed append", got)
	}
}

func TestThinkRotationWhilePendingKeepsReplayEqual(t *testing.T) {
	cfg := thinkRunCfg()
	cfg.SnapshotRecords = 3
	h := newThinkHarness(t, cfg)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		started <- struct{}{}
		<-release
		return completedThinkResult(prompt)
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("thinker was not called")
	}
	if h.sess.St.LLM == nil || !h.sess.St.LLM.Pending {
		t.Fatalf("pending state missing: %+v", h.sess.St.LLM)
	}
	// Genesis + Tick + ThinkRequested reaches SnapshotRecords=3; the next Tick
	// rotates at its settled boundary while the think request is pending.
	if err := h.tickAfter(100 * time.Millisecond); err != nil {
		t.Fatalf("rotation tick: %v", err)
	}
	stateDir := filepath.Join(h.root, "state")
	snap, err := store.LoadSnapshot(stateDir)
	if err != nil || snap == nil {
		t.Fatalf("expected snapshot after rotation: %v", err)
	}
	if snap.State.LLM == nil || !snap.State.LLM.Pending {
		t.Fatalf("snapshot did not preserve pending think: %+v", snap.State.LLM)
	}
	close(release)
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Completed == 1
	})
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	fromSnap, _, _ := core.Reduce(h.cfg, loaded.Snapshot.State, loaded.Events)
	if !reflect.DeepEqual(fromSnap, h.sess.St) {
		t.Fatal("snapshot+tail fold != live state after pending think rotation")
	}
}

func TestThinkInvalidResultMapsToSchemaFailure(t *testing.T) {
	ev := thinkEventForResult("t-0123456789abcdef", think.Result{
		OK: true, Recommendation: "bogus", Confidence: 0.5, Reason: core.LLMReasonOther,
		Model: "m", PromptSHA256: strings.Repeat("a", 64),
	})
	f, ok := ev.(core.ThinkFailed)
	if !ok || f.Failure != core.LLMFailureSchema {
		t.Fatalf("invalid result mapped to %#v", ev)
	}
}
