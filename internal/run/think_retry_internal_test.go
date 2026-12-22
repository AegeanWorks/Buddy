package run

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/think"
)

func TestThinkTimeoutAllowsRetryWithoutFabricatedFailure(t *testing.T) {
	cfg := thinkRunCfg()
	h := newThinkHarness(t, cfg)
	started := make(chan int, 2)
	releaseFirst := make(chan struct{})
	var calls atomic.Int32
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		n := int(calls.Add(1))
		started <- n
		if n == 1 {
			<-releaseFirst // ignore ctx: simulate a hung provider call
		}
		return completedThinkResult(prompt)
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatalf("start tick: %v", err)
	}
	select {
	case n := <-started:
		if n != 1 {
			t.Fatalf("first call number = %d", n)
		}
	case <-time.After(time.Second):
		t.Fatal("first think call not started")
	}
	if err := h.tickAfter(2 * time.Second); err != nil {
		t.Fatalf("timeout tick: %v", err)
	}
	if h.sess.St.LLM == nil || h.sess.St.LLM.Pending || h.sess.St.LLM.Timeouts != 1 {
		t.Fatalf("timeout state = %+v", h.sess.St.LLM)
	}
	// Advance to the next cadence while the first hung call is still undrained;
	// the retry must reach the provider instead of fabricating ThinkFailed{other}.
	if err := h.tickAfter(8 * time.Second); err != nil {
		t.Fatalf("retry tick: %v", err)
	}
	select {
	case n := <-started:
		if n != 2 {
			t.Fatalf("second call number = %d", n)
		}
	case <-time.After(time.Second):
		t.Fatal("retry think call was blocked by stale timeout state")
	}
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Completed == 1
	})
	if llm := h.sess.St.LLM; llm.Requests != 2 || llm.Timeouts != 1 || llm.Failed != 0 || llm.Completed != 1 {
		t.Fatalf("retry accounting = %+v", llm)
	}
	close(releaseFirst)
	h.waitFor(t, func(st core.State) bool {
		return st.LLM != nil && st.LLM.Ignored == 1
	})
	if llm := h.sess.St.LLM; llm.Completed != 1 || llm.Failed != 0 || llm.Ignored != 1 {
		t.Fatalf("late result accounting = %+v", llm)
	}
	h.replayEqualsLive(t)
	assertThinkSettled(t, h)
}
