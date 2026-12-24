package safety_test

import (
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/safety"
)

func TestGovernorWorldRequestAdapterMatrix(t *testing.T) {
	now := time.Unix(1000, 0)
	hash := strings.Repeat("a", 64)
	id := "e-0123456789abcdef"
	base := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: hash}

	// No adapter: world-request is denied for every delivery.
	for _, d := range []core.DeliveryClass{core.DeliveryInlineTrusted, core.DeliveryAsync} {
		req := base
		req.Delivery = d
		if err := safety.New(config.Default(), now).Allow(req, now); err == nil {
			t.Fatalf("world-request delivery %d allowed without an adapter", d)
		}
	}

	// Workspace: inline trusted only, targetless, valid task hash.
	wsCfg := config.Default()
	wsCfg.WorldAdapter = config.WorldAdapterWorkspace
	inline := base
	inline.Delivery = core.DeliveryInlineTrusted
	if err := safety.New(wsCfg, now).Allow(inline, now); err != nil {
		t.Fatalf("workspace inline world-request rejected: %v", err)
	}
	async := base
	async.Delivery = core.DeliveryAsync
	if err := safety.New(wsCfg, now).Allow(async, now); err == nil {
		t.Fatal("workspace async world-request allowed")
	}
	targeted := inline
	targeted.To = "peer-a"
	if err := safety.New(wsCfg, now).Allow(targeted, now); err == nil {
		t.Fatal("workspace targeted world-request allowed")
	}
	badHash := inline
	badHash.TaskHash = "short"
	if err := safety.New(wsCfg, now).Allow(badHash, now); err == nil {
		t.Fatal("workspace bad-hash world-request allowed")
	}

	// HTTP: async only, targetless, valid task hash.
	httpCfg := config.Default()
	httpCfg.WorldAdapter = config.WorldAdapterHTTP
	if err := safety.New(httpCfg, now).Allow(async, now); err != nil {
		t.Fatalf("http async world-request rejected: %v", err)
	}
	if err := safety.New(httpCfg, now).Allow(inline, now); err == nil {
		t.Fatal("http inline world-request allowed")
	}
	targetedHTTP := async
	targetedHTTP.To = "peer-a"
	if err := safety.New(httpCfg, now).Allow(targetedHTTP, now); err == nil {
		t.Fatal("http targeted world-request allowed")
	}
	badHashHTTP := async
	badHashHTTP.TaskHash = "short"
	if err := safety.New(httpCfg, now).Allow(badHashHTTP, now); err == nil {
		t.Fatal("http bad-hash world-request allowed")
	}
}
