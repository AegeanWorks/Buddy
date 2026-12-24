package effect_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/worldadapter"
)

func TestRemoteAdapterEffectPlanRunAndTamper(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/requests/e-0123456789abcdef" {
			t.Errorf("unexpected remote call %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"kind":"http-request"`) {
			t.Errorf("remote body = %s", body)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", srv.URL)

	dir := t.TempDir()
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterHTTP
	a, err := worldadapter.ForConfig(cfg, dir)
	if err != nil || a == nil {
		t.Fatalf("ForConfig(http) = %v, %v", a, err)
	}
	ra, ok := a.(worldadapter.RemoteAdapter)
	if !ok {
		t.Fatalf("http adapter does not implement RemoteAdapter: %T", a)
	}
	eff := effect.NewWithAdapter(dir, a)
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	req := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", Delivery: core.DeliveryAsync, TaskHash: hash}
	body, err := a.RenderRequest(req, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatalf("Plan remote: %v", err)
	}
	if plan.Path != ra.PlannedPath(id) || plan.TaskHash != hash || plan.ID != id || plan.Type != core.WorldEffectRequest {
		t.Fatalf("remote plan = %+v", plan)
	}
	if res := effect.NewWithAdapter(dir, a).Run(req, plan, body); !res.OK || res.Path != plan.Path || res.Hash != plan.ContentHash {
		t.Fatalf("remote Run = %+v", res)
	}
	// Tampered plan path (e.g. decoded from a forged log) is denied.
	tampered := plan
	tampered.Path = "remote:http/e-0000000000000000"
	if res := eff.Run(req, tampered, body); res.OK || !res.Denied {
		t.Fatalf("tampered remote path = %+v, want denied", res)
	}
	// Tampered content hash is denied.
	badHash := plan
	badHash.ContentHash = strings.Repeat("0", 64)
	if res := eff.Run(req, badHash, body); res.OK || !res.Denied {
		t.Fatalf("tampered remote hash = %+v, want denied", res)
	}
	// Inline delivery is denied by the http adapter (async only).
	inline := req
	inline.Delivery = core.DeliveryInlineTrusted
	if _, err := eff.Plan(inline, body); err == nil || !effect.IsDenied(err) {
		t.Fatalf("inline http Plan err = %v, want denial", err)
	}
}
