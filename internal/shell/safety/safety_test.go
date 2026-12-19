package safety_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/safety"
)

func TestGovernorAllowsAndVetoes(t *testing.T) {
	cfg := config.Default()
	cfg.EffectsPerMin = 2
	g := safety.New(cfg, time.Unix(1000, 0))
	req := core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal"}
	now := time.Unix(1000, 0)
	if err := g.Allow(core.EffectRequested{Type: "run-command"}, now); err == nil {
		t.Fatal("unknown effect type must be vetoed")
	}
	if err := g.Allow(req, now); err != nil {
		t.Fatalf("1st allow: %v", err)
	}
	if err := g.Allow(req, now); err != nil {
		t.Fatalf("2nd allow: %v", err)
	}
	if err := g.Allow(req, now); err == nil {
		t.Fatal("3rd within the minute should be vetoed")
	}
	// A minute later the window resets.
	if err := g.Allow(req, now.Add(time.Minute)); err != nil {
		t.Fatalf("after a minute the window should reset: %v", err)
	}
}

// A backward clock jump must not freeze the minute window (previously the elapsed
// time went negative, so the window never reset and every effect was vetoed).
func TestGovernorBackwardClockResetsWindow(t *testing.T) {
	cfg := config.Default()
	cfg.EffectsPerMin = 1
	g := safety.New(cfg, time.Unix(10_000, 0))
	req := core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal"}
	t0 := time.Unix(10_000, 0)
	if err := g.Allow(req, t0); err != nil {
		t.Fatalf("allow: %v", err)
	}
	// clock jumps backward
	earlier := t0.Add(-time.Hour)
	if err := g.Allow(req, earlier); err != nil {
		t.Fatalf("backward jump must reset the window, got %v", err)
	}
}

// The kill-file poll signals once when the file appears and stops promptly on
// context cancellation (the doRun cleanup waits on it before releasing the lock).
func TestGovernorDeliveryMatrixAndIDValidation(t *testing.T) {
	cfg := config.Default()
	now := time.Unix(1000, 0)
	msg := core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-message", KindName: "reply", To: "peer-a"}
	// write-message is inline-trusted only.
	g := safety.New(cfg, now)
	if err := g.Allow(msg, now); err != nil {
		t.Fatalf("inline write-message should be allowed: %v", err)
	}
	for _, d := range []core.DeliveryClass{core.DeliveryAsync, core.DeliveryEgress} {
		bad := msg
		bad.Delivery = d
		if err := safety.New(cfg, now).Allow(bad, now); err == nil {
			t.Errorf("write-message delivery %d must be vetoed", d)
		}
	}
	// Invalid IDs, bad targets and To on write-journal are vetoed.
	for _, bad := range []core.EffectRequested{
		{ID: "bad-id", Type: "write-journal"},
		{ID: "e-0123456789abcdef", Type: "write-journal", To: "peer-a"},
		{ID: "e-0123456789abcdef", Type: "write-message", To: "Bad Peer"},
	} {
		if err := safety.New(cfg, now).Allow(bad, now); err == nil {
			t.Errorf("request should be vetoed: %+v", bad)
		}
	}
	// write-journal async remains allowed.
	jr := core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal", Delivery: core.DeliveryAsync}
	if err := safety.New(cfg, now).Allow(jr, now); err != nil {
		t.Fatalf("async journal should remain allowed: %v", err)
	}
}

func TestPollKillFileSignalsAndCancels(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kill")
	out := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		safety.PollKillFile(context.Background(), path, 5*time.Millisecond, out)
	}()
	select {
	case <-out:
		t.Fatal("kill file signalled before it existed")
	case <-time.After(15 * time.Millisecond):
	}
	if err := os.WriteFile(path, []byte("stop"), 0o644); err != nil {
		t.Fatal(err)
	}
	select {
	case <-out:
	case <-time.After(time.Second):
		t.Fatal("kill file creation was not signalled")
	}
	<-done

	// With no file, cancellation stops the poller without signalling.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	out2 := make(chan struct{}, 1)
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		safety.PollKillFile(ctx, path, 5*time.Millisecond, out2)
	}()
	cancel()
	select {
	case <-done2:
	case <-time.After(time.Second):
		t.Fatal("PollKillFile did not exit on context cancellation")
	}
	select {
	case <-out2:
		t.Fatal("cancelled poller must not signal")
	default:
	}
}
