package run

import (
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
)

func TestStallThresholdFloorAndScaling(t *testing.T) {
	cases := []struct {
		interval time.Duration
		want     time.Duration
	}{
		{500 * time.Millisecond, 2 * time.Second},
		{time.Second, 2 * time.Second},
		{2 * time.Second, 4 * time.Second},
		{10 * time.Second, 20 * time.Second},
		{0, 2 * time.Second},
	}
	for _, tc := range cases {
		if got := stallThreshold(tc.interval); got != tc.want {
			t.Fatalf("stallThreshold(%s) = %s, want %s", tc.interval, got, tc.want)
		}
	}
}

func TestStallDetectorExcludesProcessingAndUsesWaitGap(t *testing.T) {
	h := newThinkHarness(t, config.Default())
	h.r.SetInterval(500 * time.Millisecond)
	if err := h.r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("initial tick: %v", err)
	}
	base := h.clk.Now()
	now := base.Add(3 * time.Second)
	h.clk.Advance(3 * time.Second)

	// Simulate a long previous tick: its start was 3s ago, but it completed only
	// 100ms ago, so the actual wait before this tick was 100ms (no stall).
	h.r.last = now.Add(-3 * time.Second)
	h.r.lastEnd = now.Add(-100 * time.Millisecond)
	if err := h.r.Tick(now); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if h.r.Stalls() != 0 {
		t.Fatalf("processing time counted as a stall: stalls=%d", h.r.Stalls())
	}

	// A real 2.1s wait after tick completion exceeds the 2s floor and counts.
	h.clk.Advance(2100 * time.Millisecond)
	next := h.clk.Now()
	h.r.last = next.Add(-2100 * time.Millisecond)
	h.r.lastEnd = next.Add(-2100 * time.Millisecond)
	if err := h.r.Tick(next); err != nil {
		t.Fatalf("tick 2: %v", err)
	}
	if h.r.Stalls() != 1 {
		t.Fatalf("real wait gap did not count as stall: stalls=%d", h.r.Stalls())
	}
	h.replayEqualsLive(t)
}

func TestStallThresholdUsesLadderCadence(t *testing.T) {
	h := newThinkHarness(t, config.Default())
	h.r.SetInterval(2 * time.Second)
	if err := h.r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("initial tick: %v", err)
	}
	h.sess.St.DegLevel = 1
	base := h.clk.Now()
	now := base.Add(5 * time.Second)
	h.clk.Advance(5 * time.Second)
	h.r.last = now.Add(-5 * time.Second)
	h.r.lastEnd = now.Add(-5 * time.Second)
	if err := h.r.Tick(now); err != nil {
		t.Fatalf("coalesced tick: %v", err)
	}
	// DegLevel=1 is synced in Tick; cadence at rung 1 is 4s, so the threshold is
	// max(2s, 2*4s)=8s; a 5s wait
	// must not count as a stall.
	if h.r.Stalls() != 0 {
		t.Fatalf("cadence-scaled threshold misreported stall: stalls=%d", h.r.Stalls())
	}
}

type seqClock struct {
	times []time.Time
	i     int
}

func (c *seqClock) Now() time.Time {
	if c.i < len(c.times) {
		t := c.times[c.i]
		c.i++
		return t
	}
	if len(c.times) == 0 {
		return time.Time{}
	}
	return c.times[len(c.times)-1]
}

func TestStallBaselineRecordsTickEnd(t *testing.T) {
	h := newThinkHarness(t, config.Default())
	now := h.clk.Now()
	end := now.Add(100 * time.Millisecond)
	h.r.clk = &seqClock{times: []time.Time{now, now, end, end}}
	if err := h.r.Tick(now); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if !h.r.lastEnd.Equal(end) {
		t.Fatalf("lastEnd = %s, want tick end %s", h.r.lastEnd, end)
	}
}

func TestStallBaselineClearedOnHalt(t *testing.T) {
	h := newThinkHarness(t, config.Default())
	if err := h.r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("initial tick: %v", err)
	}
	if h.r.lastEnd.IsZero() {
		t.Fatal("baseline should be set after a good tick")
	}
	h.r.cfg.SnapshotRecords = 0
	h.r.cfg.MaxLogBytes = 1
	if err := h.r.Tick(h.clk.Now()); err == nil || !strings.Contains(err.Error(), "halted:") {
		t.Fatalf("expected cap halt, got %v", err)
	}
	if !h.r.lastEnd.IsZero() {
		t.Fatalf("lastEnd should clear on halt, got %s", h.r.lastEnd)
	}
}
