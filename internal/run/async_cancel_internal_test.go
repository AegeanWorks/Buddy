package run

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
)

func TestAsyncInTickCancellationOnHalt(t *testing.T) {
	h := newAsyncHarness(t)
	started := make(chan struct{})
	canceled := make(chan struct{})
	h.r.runEffect = func(ctx context.Context, req core.EffectRequested, plan core.EffectPlanned, body string) effect.Result {
		close(started)
		<-ctx.Done()
		close(canceled)
		return effect.Result{Canceled: true, Path: plan.Path, Reason: "canceled"}
	}
	req := core.EffectRequested{ID: "e-0000000000000b05", Type: "write-journal", KindName: "self", Delivery: core.DeliveryAsync}
	if err := h.r.processRequest(req, h.clk.Now()); err != nil {
		t.Fatalf("processRequest async: %v", err)
	}
	<-started
	oversize := filepath.Join(h.world, "inbox", "oversize.bin")
	if err := os.WriteFile(oversize, make([]byte, h.cfg.MaxBytesPerFile+1), 0o644); err != nil {
		t.Fatal(err)
	}
	err := h.r.Tick(h.clk.Now())
	if err == nil || !strings.Contains(err.Error(), "halted:") {
		t.Fatalf("expected caps halt, got %v", err)
	}
	select {
	case <-canceled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight async effect was not canceled by halt")
	}
	if settleErr := h.r.SettleAsync(h.clk.Now()); settleErr == nil || !strings.Contains(settleErr.Error(), "canceled") {
		t.Fatalf("expected canceled settle error, got %v", settleErr)
	}
	if h.sess.St.Mode != core.ModeHalt || h.sess.St.ActiveEffectID != "" {
		t.Fatalf("state after canceled async: mode=%d active=%q", h.sess.St.Mode, h.sess.St.ActiveEffectID)
	}
	stateDir := filepath.Join(h.root, "state")
	if effect.LeaseExists(stateDir, req.ID) {
		t.Fatal("canceled async effect must release its lease")
	}
	if _, err := os.Stat(filepath.Join(h.world, "journal", req.ID+".md")); !os.IsNotExist(err) {
		t.Fatalf("canceled async effect must not write artifact, stat err=%v", err)
	}
	recs, err := store.ReadSequenced(filepath.Join(stateDir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, r := range recs {
		evs = append(evs, r.Event)
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatal("live state != replay after canceled async effect")
	}
}
