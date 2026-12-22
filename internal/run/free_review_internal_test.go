package run

import (
	"context"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/think"
)

func TestCancelAsyncRetainsThinkSingleFlightUntilDrain(t *testing.T) {
	cfg := thinkRunCfg()
	h := newThinkHarness(t, cfg)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		started <- struct{}{}
		<-release // ignore ctx: cancel must not free single-flight before drain
		return completedThinkResult(prompt)
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatalf("start tick: %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("thinker not started")
	}
	h.r.cancelAsync()
	if h.r.thinkInFlightID == "" || h.r.thinkCancel == nil {
		t.Fatal("cancelAsync released think single-flight before completion drained")
	}
	close(release)
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Completed == 1
	})
	if h.r.thinkInFlightID != "" || h.r.thinkCancel != nil {
		t.Fatal("draining completion did not clear in-flight think handle")
	}
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
}

func TestHaltTickResetsDTBaseline(t *testing.T) {
	h := newThinkHarness(t, config.Default())
	h.r.SetInterval(500 * time.Millisecond)
	if err := h.r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("initial tick: %v", err)
	}
	h.sess.St.Mode = core.ModeHalt
	h.clk.Advance(10 * time.Second)
	haltNow := h.clk.Now()
	if err := h.r.Tick(haltNow); err == nil {
		t.Fatal("halted tick should fail")
	}
	if !h.r.last.Equal(haltNow) {
		t.Fatalf("halt tick did not reset dt baseline: last=%s want=%s", h.r.last, haltNow)
	}
	h.sess.St.Mode = core.ModeAwake
	if err := h.r.Tick(haltNow); err != nil {
		t.Fatalf("post-resume tick: %v", err)
	}
	if h.sess.St.LivedSeconds != 0 {
		t.Fatalf("first post-halt tick folded stale dt: lived=%v", h.sess.St.LivedSeconds)
	}
}
