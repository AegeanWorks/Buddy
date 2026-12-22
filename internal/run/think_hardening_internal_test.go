package run

import (
	"context"
	"sort"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/think"
)

func assertThinkSettled(t *testing.T, h *thinkHarness) {
	t.Helper()
	if h.r.thinkCancel != nil {
		t.Fatal("thinkCancel still set after settle")
	}
	done := make(chan struct{})
	go func() {
		h.r.thinkWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("think goroutine leaked after settle")
	}
	h.r.thinkMu.Lock()
	pending := len(h.r.thinkDone)
	h.r.thinkMu.Unlock()
	if pending != 0 {
		t.Fatalf("undrained think completions after settle: %d", pending)
	}
	if h.r.thinkInFlightID != "" {
		t.Fatalf("thinkInFlightID still set after settle: %q", h.r.thinkInFlightID)
	}
}

func TestThinkTickLatencyBudgetWithSlowThinker(t *testing.T) {
	cfg := thinkRunCfg()
	cfg.LLMTimeoutMs = 60000
	h := newThinkHarness(t, cfg)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	h.r.SetThinker(thinkFunc(func(ctx context.Context, prompt []byte) think.Result {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return think.Result{Failure: core.LLMFailureCanceled, Model: "fake-model", PromptSHA256: think.PromptDigest(prompt)}
		}
		return completedThinkResult(prompt)
	}))
	if err := h.tickAfter(10 * time.Second); err != nil {
		t.Fatalf("start tick: %v", err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("slow thinker was not called")
	}
	var p99 time.Duration
	passed := false
	for attempt := 0; attempt < 3 && !passed; attempt++ {
		durations := make([]time.Duration, 0, 50)
		for i := 0; i < 50; i++ {
			start := time.Now()
			if err := h.r.Tick(h.clk.Now()); err != nil {
				t.Fatalf("pending tick %d: %v", i, err)
			}
			durations = append(durations, time.Since(start))
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		p99 = durations[len(durations)*99/100]
		if p99 <= 100*time.Millisecond {
			passed = true
		}
	}
	if !passed {
		t.Fatalf("tick p99 with slow thinker = %s, budget <100ms (after 3 attempts)", p99)
	}
	if h.sess.St.LLM == nil || h.sess.St.LLM.Requests != 1 || !h.sess.St.LLM.Pending {
		t.Fatalf("pending state during slow thinker = %+v", h.sess.St.LLM)
	}
	close(release)
	if err := h.r.SettleAsync(h.clk.Now()); err != nil {
		t.Fatalf("SettleAsync: %v", err)
	}
	assertThinkSettled(t, h)
}
