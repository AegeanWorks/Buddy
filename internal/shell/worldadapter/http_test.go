package worldadapter_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/worldadapter"
)

func httpCfg() config.Config {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterHTTP
	return cfg
}

func newHTTPAdapter(t *testing.T, cfg config.Config, rawURL string) worldadapter.Adapter {
	t.Helper()
	t.Setenv("BUDDY_WORLD_HTTP_URL", rawURL)
	a, err := worldadapter.ForConfig(cfg, t.TempDir())
	if err != nil || a == nil {
		t.Fatalf("ForConfig(http) = %v, %v", a, err)
	}
	return a
}

func TestHTTPAdapterRegistryAndMetadata(t *testing.T) {
	if !worldadapter.Known(config.WorldAdapterHTTP) {
		t.Fatal("http adapter not registered")
	}
	cfg := httpCfg()
	if dirs := worldadapter.ArtifactDirsFor(cfg); dirs != nil {
		t.Fatalf("http ArtifactDirsFor = %v, want nil (remote adapter)", dirs)
	}
	if dirs := worldadapter.StateDirsFor(cfg); dirs != nil {
		t.Fatalf("http StateDirsFor = %v, want nil", dirs)
	}
	all := worldadapter.AllStateDirs()
	foundWorkspace := false
	for _, parts := range all {
		if len(parts) == 1 && parts[0] == "workspace" {
			foundWorkspace = true
		}
	}
	if !foundWorkspace {
		t.Fatalf("AllStateDirs = %v, want workspace", all)
	}
	a := newHTTPAdapter(t, cfg, "http://127.0.0.1:1")
	ra, ok := a.(worldadapter.RemoteAdapter)
	if !ok {
		t.Fatalf("http adapter does not implement RemoteAdapter: %T", a)
	}
	if a.Name() != config.WorldAdapterHTTP || ra.EffectType() != core.WorldEffectRequest {
		t.Fatalf("http adapter metadata mismatch")
	}
	if err := a.EnsureLayout(); err != nil {
		t.Fatalf("http EnsureLayout = %v, want nil", err)
	}
	if got := ra.PlannedPath("e-0123456789abcdef"); got != "remote:http/e-0123456789abcdef" {
		t.Fatalf("PlannedPath = %q", got)
	}
	rec, ok := a.(worldadapter.ArtifactReconciler)
	if !ok {
		t.Fatalf("http adapter does not implement ArtifactReconciler: %T", a)
	}
	if m, d, h := rec.ArtifactCheck("remote:http/e-0123456789abcdef", "h"); m || d || !h {
		t.Fatalf("ArtifactCheck(remote) = %v %v %v, want false false true", m, d, h)
	}
	if m, d, h := rec.ArtifactCheck("/w/journal/x.md", "h"); m || d || h {
		t.Fatalf("ArtifactCheck(local path) = %v %v %v, want unhandled", m, d, h)
	}
}

func TestHTTPAdapterValidateAndRenderRequest(t *testing.T) {
	a := newHTTPAdapter(t, httpCfg(), "http://127.0.0.1:1")
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	good := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", Delivery: core.DeliveryAsync, TaskHash: hash}
	if err := a.ValidateRequest(good); err != nil {
		t.Fatalf("valid http request rejected: %v", err)
	}
	bad := []core.EffectRequested{
		{ID: id, Type: "write-journal", Delivery: core.DeliveryAsync, TaskHash: hash},
		{ID: id, Type: core.WorldEffectRequest, Delivery: core.DeliveryInlineTrusted, TaskHash: hash},
		{ID: id, Type: core.WorldEffectRequest, To: "peer-a", Delivery: core.DeliveryAsync, TaskHash: hash},
		{ID: "bad", Type: core.WorldEffectRequest, Delivery: core.DeliveryAsync, TaskHash: hash},
		{ID: id, Type: core.WorldEffectRequest, Delivery: core.DeliveryAsync, TaskHash: "short"},
	}
	for _, req := range bad {
		if err := a.ValidateRequest(req); err == nil {
			t.Fatalf("ValidateRequest accepted %+v", req)
		}
	}
	body, err := a.RenderRequest(good, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatalf("RenderRequest: %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal([]byte(body), &wire); err != nil {
		t.Fatalf("request body JSON: %v", err)
	}
	if wire["kind"] != "http-request" || wire["id"] != id || wire["from"] != "buddy-test" || wire["task_hash"] != hash || wire["schema"] != float64(1) {
		t.Fatalf("http request body = %v", wire)
	}
	if !strings.HasSuffix(body, "\n") {
		t.Fatalf("request body not newline-terminated: %q", body)
	}
	inline := good
	inline.Delivery = core.DeliveryInlineTrusted
	if _, err := a.RenderRequest(inline, "buddy-test", "2026-01-02T03:04:05Z"); err == nil {
		t.Fatal("RenderRequest accepted inline delivery for http")
	}
}

func TestHTTPAdapterSenseTasksAndResults(t *testing.T) {
	id := "e-0123456789abcdef"
	hash := strings.Repeat("b", 64)
	var authSeen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authSeen = append(authSeen, r.Header.Get("Authorization"))
		if r.Header.Get("User-Agent") != "buddy-world-http/1" {
			t.Errorf("unexpected User-Agent %q", r.Header.Get("User-Agent"))
		}
		switch r.URL.Path {
		case "/tasks":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"schema":1,"tasks":[{"schema":1,"id":"task-a","ref":"r1"},{"schema":1,"id":"task-b"}]}`)
		case "/results":
			_, _ = io.WriteString(w, `{"schema":1,"results":[{"schema":1,"request_id":"`+id+`","task_hash":"`+hash+`","ok":true,"code":"done"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "tok-secret")
	a := newHTTPAdapter(t, httpCfg(), srv.URL)

	evs := a.Sense()
	if len(evs) != 3 {
		t.Fatalf("Sense = %+v, want 2 tasks + 1 result", evs)
	}
	canonA := []byte(`{"schema":1,"id":"task-a","ref":"r1"}`)
	sumA := sha256.Sum256(canonA)
	wantA := hex.EncodeToString(sumA[:])
	canonB := []byte(`{"schema":1,"id":"task-b"}`)
	sumB := sha256.Sum256(canonB)
	wantB := hex.EncodeToString(sumB[:])
	p0, ok := evs[0].(core.Perceived)
	if !ok || p0.Source != core.WorldSourceHTTP || p0.Hash != wantA || p0.Size != int64(len(canonA)) || !p0.IsNovel || p0.Preview != "" {
		t.Fatalf("task-a Perceived = %+v", evs[0])
	}
	p1, ok := evs[1].(core.Perceived)
	if !ok || p1.Source != core.WorldSourceHTTP || p1.Hash != wantB || p1.Size != int64(len(canonB)) || !p1.IsNovel {
		t.Fatalf("task-b Perceived = %+v", evs[1])
	}
	res, ok := evs[2].(core.WorldResult)
	if !ok || res != (core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}) {
		t.Fatalf("result = %+v", evs[2])
	}
	for _, got := range authSeen {
		if got != "Bearer tok-secret" {
			t.Fatalf("Authorization = %q, want bearer token", got)
		}
	}

	// 204 No Content for both polls → no events.
	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer empty.Close()
	aEmpty := newHTTPAdapter(t, httpCfg(), empty.URL)
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "")
	if evs := aEmpty.Sense(); len(evs) != 0 {
		t.Fatalf("204 Sense = %+v, want none", evs)
	}
}

func TestHTTPAdapterSenseFailuresFailClosed(t *testing.T) {
	// Missing URL → HaltVeto.
	aMissing := newHTTPAdapter(t, httpCfg(), "")
	if evs := aMissing.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltVeto}) {
		t.Fatalf("missing URL sense = %+v, want HaltVeto", evs)
	}

	// Non-loopback http / https without allow_remote and http with allow_remote → HaltVeto.
	for _, tc := range []struct {
		url string
		cfg config.Config
	}{
		{"http://example.com", httpCfg()},
		{"http://10.0.0.1:8080", httpCfg()},
		{"https://example.com", httpCfg()},
		{"http://example.com", func() config.Config { c := httpCfg(); c.WorldAllowRemote = true; return c }()},
		{"https://user:pass@example.com", httpCfg()},
		{"ftp://127.0.0.1", httpCfg()},
		{"http://127.0.0.1/?x=1", httpCfg()},
	} {
		a := newHTTPAdapter(t, tc.cfg, tc.url)
		if evs := a.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltVeto}) {
			t.Fatalf("URL %q sense = %+v, want HaltVeto", tc.url, evs)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tasks":
			_, _ = io.WriteString(w, `{"schema":1,"tasks":[]}`)
		case "/results":
			_, _ = io.WriteString(w, `{"schema":1,"results":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	a := newHTTPAdapter(t, httpCfg(), srv.URL)
	if evs := a.Sense(); len(evs) != 0 {
		t.Fatalf("empty poll = %+v", evs)
	}

	cases := []struct {
		name   string
		path   string
		body   string
		status int
		want   core.HaltReason
	}{
		{"tasks-invalid-json", "/tasks", `{not json`, 200, core.HaltCaps},
		{"tasks-wrong-schema", "/tasks", `{"schema":2,"tasks":[]}`, 200, core.HaltCaps},
		{"tasks-unknown-field", "/tasks", `{"schema":1,"tasks":[],"extra":1}`, 200, core.HaltCaps},
		{"tasks-missing-field", "/tasks", `{"schema":1}`, 200, core.HaltCaps},
		{"tasks-null", "/tasks", `{"schema":1,"tasks":null}`, 200, core.HaltCaps},
		{"tasks-bad-id", "/tasks", `{"schema":1,"tasks":[{"schema":1,"id":"bad id"}]}`, 200, core.HaltCaps},
		{"tasks-bad-ref", "/tasks", `{"schema":1,"tasks":[{"schema":1,"id":"ok","ref":"bad ref"}]}`, 200, core.HaltCaps},
		{"tasks-unknown-task-field", "/tasks", `{"schema":1,"tasks":[{"schema":1,"id":"ok","extra":true}]}`, 200, core.HaltCaps},
		{"tasks-oversize", "/tasks", `{"schema":1,"tasks":[]}` + strings.Repeat(" ", 70*1024), 200, core.HaltCaps},
		{"tasks-too-many", "/tasks", `{"schema":1,"tasks":[` + strings.Repeat(`{"schema":1,"id":"a"},`, 65) + `{"schema":1,"id":"b"}]}`, 200, core.HaltCaps},
		{"tasks-500", "/tasks", `oops`, 500, core.HaltPerceive},
		{"results-invalid", "/results", `{"schema":1,"results":[{"schema":1,"request_id":"bad","task_hash":"` + strings.Repeat("a", 64) + `","ok":true,"code":"done"}]}`, 200, core.HaltCaps},
		{"results-500", "/results", `oops`, 500, core.HaltPerceive},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.path {
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
					return
				}
				_, _ = io.WriteString(w, `{"schema":1,"tasks":[]}`)
				if r.URL.Path == "/results" {
					_, _ = io.WriteString(w, `{"schema":1,"results":[]}`)
				}
			}))
			defer bad.Close()
			ad := newHTTPAdapter(t, httpCfg(), bad.URL)
			evs := ad.Sense()
			if len(evs) != 1 {
				t.Fatalf("Sense = %+v, want single Halted", evs)
			}
			if h, ok := evs[0].(core.Halted); !ok || h.Reason != tc.want {
				t.Fatalf("Sense = %+v, want Halted{%v}", evs, tc.want)
			}
		})
	}

	// Unreachable server → HaltPerceive.
	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	closedURL := closed.URL
	closed.Close()
	aClosed := newHTTPAdapter(t, httpCfg(), closedURL)
	if evs := aClosed.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltPerceive}) {
		t.Fatalf("closed server sense = %+v, want HaltPerceive", evs)
	}
}

func TestHTTPAdapterExecuteEffect(t *testing.T) {
	id := "e-0123456789abcdef"
	hash := strings.Repeat("c", 64)
	req := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", Delivery: core.DeliveryAsync, TaskHash: hash}
	adapterCfg := httpCfg()
	a := newHTTPAdapter(t, adapterCfg, "http://127.0.0.1:1")
	ra := a.(worldadapter.RemoteAdapter)
	body, err := a.RenderRequest(req, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	plan := core.EffectPlanned{ID: id, Type: core.WorldEffectRequest, Path: ra.PlannedPath(id), ContentHash: hex.EncodeToString(sum[:]), TaskHash: hash}

	var gotPath, gotKey, gotAuth, gotBody string
	status := http.StatusNoContent
	respBody := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		gotPath = r.URL.Path
		gotKey = r.Header.Get("Idempotency-Key")
		gotAuth = r.Header.Get("Authorization")
		raw, _ := io.ReadAll(r.Body)
		gotBody = string(raw)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, respBody)
	}))
	defer srv.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", srv.URL)
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "tok-2")

	// 204 No Content → success.
	res := ra.ExecuteEffect(t.Context(), req, plan, body)
	if !res.OK || res.Hash != plan.ContentHash || res.Path != plan.Path || res.Reason != "" {
		t.Fatalf("204 ExecuteEffect = %+v", res)
	}
	if gotPath != "/requests/"+id || gotKey != id || gotAuth != "Bearer tok-2" || gotBody != body {
		t.Fatalf("request seen: path=%q key=%q auth=%q body=%q", gotPath, gotKey, gotAuth, gotBody)
	}

	// 200 with strict matching ack → success.
	status = http.StatusOK
	respBody = `{"schema":1,"request_id":"` + id + `"}`
	if res := ra.ExecuteEffect(t.Context(), req, plan, body); !res.OK {
		t.Fatalf("200 ack ExecuteEffect = %+v", res)
	}
	// Mismatched ack id → schema failure.
	respBody = `{"schema":1,"request_id":"e-0000000000000000"}`
	if res := ra.ExecuteEffect(t.Context(), req, plan, body); res.OK || res.Reason != "http-schema" || res.Denied {
		t.Fatalf("mismatched ack = %+v, want http-schema", res)
	}
	// Invalid ack JSON → schema failure.
	respBody = `{bad`
	if res := ra.ExecuteEffect(t.Context(), req, plan, body); res.OK || res.Reason != "http-schema" {
		t.Fatalf("bad ack = %+v, want http-schema", res)
	}
	// 500 → status failure token, no sealed reason.
	status = http.StatusInternalServerError
	respBody = "secret server error body"
	res = ra.ExecuteEffect(t.Context(), req, plan, body)
	if res.OK || res.Reason != "http-status-500" || res.Denied || strings.Contains(res.Reason, "secret") {
		t.Fatalf("500 ExecuteEffect = %+v", res)
	}

	// Timeout: slow handler exceeds WorldTimeoutMs (100ms min).
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(400 * time.Millisecond)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer slow.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", slow.URL)
	timeoutCfg := httpCfg()
	timeoutCfg.WorldTimeoutMs = 100
	aTimeout := newHTTPAdapter(t, timeoutCfg, slow.URL)
	raTimeout := aTimeout.(worldadapter.RemoteAdapter)
	res = raTimeout.ExecuteEffect(t.Context(), req, plan, body)
	if res.OK || res.Reason != "http-timeout" || res.Canceled || res.Denied {
		t.Fatalf("timeout ExecuteEffect = %+v, want http-timeout", res)
	}

	// Canceled context → Canceled.
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	res = raTimeout.ExecuteEffect(cancelCtx, req, plan, body)
	if res.OK || !res.Canceled || res.Reason != "canceled" {
		t.Fatalf("canceled ExecuteEffect = %+v, want canceled", res)
	}

	// Invalid delivery (inline) → config denial.
	badReq := req
	badReq.Delivery = core.DeliveryInlineTrusted
	if res := ra.ExecuteEffect(t.Context(), badReq, plan, body); res.OK || !res.Denied || res.Reason != "http-config" {
		t.Fatalf("inline ExecuteEffect = %+v, want http-config denial", res)
	}

	// A redirect is never followed.
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	defer redirect.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", redirect.URL)
	aRedir := newHTTPAdapter(t, httpCfg(), redirect.URL)
	if res := aRedir.(worldadapter.RemoteAdapter).ExecuteEffect(t.Context(), req, plan, body); res.OK || res.Reason != "http-status-302" {
		t.Fatalf("redirect ExecuteEffect = %+v, want http-status-302", res)
	}
}

func TestProtocolRejectsDuplicateKeysAndInvalidTimestamp(t *testing.T) {
	dupTasks := []string{
		`{"schema":1,"id":"a","id":"b"}`,
		`{"schema":1,"schema":2,"id":"a"}`,
		`{"schema":1,"id":"a","ref":"r1","ref":"r2"}`,
	}
	for _, raw := range dupTasks {
		if _, err := worldadapter.ParseTask([]byte(raw)); err == nil {
			t.Fatalf("ParseTask accepted duplicate keys: %s", raw)
		}
	}
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	dupResults := []string{
		`{"schema":1,"request_id":"` + id + `","request_id":"e-0000000000000000","task_hash":"` + hash + `","ok":true,"code":"done"}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"ok":false,"code":"done"}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"done","code":"busy"}`,
	}
	for _, raw := range dupResults {
		if _, err := worldadapter.ParseResult([]byte(raw)); err == nil {
			t.Fatalf("ParseResult accepted duplicate keys: %s", raw)
		}
	}
	// Valid envelopes with nested arrays and distinct keys still parse.
	if _, err := worldadapter.ParseTask([]byte(`{"schema":1,"id":"ok","ref":"r1"}`)); err != nil {
		t.Fatalf("valid task rejected: %v", err)
	}
	if _, err := worldadapter.ParseResult([]byte(`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"done"}`)); err != nil {
		t.Fatalf("valid result rejected: %v", err)
	}

	// renderRequestBody rejects non-RFC3339 timestamps even within the 40-byte cap.
	body, err := worldadapter.RenderRequest(core.EffectRequested{ID: id, Type: core.WorldEffectRequest, TaskHash: hash}, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil || body == "" {
		t.Fatalf("valid RFC3339 timestamp rejected: %v", err)
	}
	for _, ts := range []string{"yesterday", "2026-01-02 03:04:05", "2026-13-02T03:04:05Z", "2026-01-02T03:04:05"} {
		if _, err := worldadapter.RenderRequest(core.EffectRequested{ID: id, Type: core.WorldEffectRequest, TaskHash: hash}, "buddy-test", ts); err == nil {
			t.Fatalf("RenderRequest accepted non-RFC3339 timestamp %q", ts)
		}
	}
}

func TestHTTPAdapterRejectsDuplicateKeysAndPerCallTimeout(t *testing.T) {
	id := "e-0123456789abcdef"
	hash := strings.Repeat("b", 64)

	// Duplicate key in a task list entry → HaltCaps.
	dupTasks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tasks" {
			_, _ = io.WriteString(w, `{"schema":1,"tasks":[{"schema":1,"id":"a","id":"evil"}]}`)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer dupTasks.Close()
	a := newHTTPAdapter(t, httpCfg(), dupTasks.URL)
	if evs := a.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltCaps}) {
		t.Fatalf("duplicate-key /tasks sense = %+v, want HaltCaps", evs)
	}

	// Duplicate key in a result entry → HaltCaps.
	dupResults := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tasks" {
			_, _ = io.WriteString(w, `{"schema":1,"tasks":[]}`)
			return
		}
		_, _ = io.WriteString(w, `{"schema":1,"results":[{"schema":1,"request_id":"`+id+`","task_hash":"`+hash+`","ok":true,"ok":false,"code":"done"}]}`)
	}))
	defer dupResults.Close()
	a2 := newHTTPAdapter(t, httpCfg(), dupResults.URL)
	if evs := a2.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltCaps}) {
		t.Fatalf("duplicate-key /results sense = %+v, want HaltCaps", evs)
	}

	// Duplicate key in the POST ack → http-schema failure.
	dupAck := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"schema":1,"request_id":"`+id+`","request_id":"e-0000000000000000"}`)
	}))
	defer dupAck.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", dupAck.URL)
	a3 := newHTTPAdapter(t, httpCfg(), dupAck.URL)
	ra := a3.(worldadapter.RemoteAdapter)
	req := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", Delivery: core.DeliveryAsync, TaskHash: hash}
	body, err := a3.RenderRequest(req, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	plan := core.EffectPlanned{ID: id, Type: core.WorldEffectRequest, Path: ra.PlannedPath(id), ContentHash: hex.EncodeToString(sum[:]), TaskHash: hash}
	if res := ra.ExecuteEffect(t.Context(), req, plan, body); res.OK || res.Reason != "http-schema" {
		t.Fatalf("duplicate-key ack = %+v, want http-schema", res)
	}

	// Each poll gets its own full timeout: with 400 ms per call, a slow /tasks
	// (280 ms) followed by a slow /results (280 ms) succeeds (a shared deadline
	// would time out /results at 120 ms remaining).
	slowCfg := httpCfg()
	slowCfg.WorldTimeoutMs = 400
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(280 * time.Millisecond)
		switch r.URL.Path {
		case "/tasks":
			_, _ = io.WriteString(w, `{"schema":1,"tasks":[]}`)
		case "/results":
			_, _ = io.WriteString(w, `{"schema":1,"results":[]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer slow.Close()
	aSlow := newHTTPAdapter(t, slowCfg, slow.URL)
	if evs := aSlow.Sense(); len(evs) != 0 {
		t.Fatalf("slow dual poll = %+v, want no events (per-call timeout)", evs)
	}
}

func TestHTTPAdapterTokenWhitespaceTrimmed(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path == "/tasks" {
			_, _ = io.WriteString(w, `{"schema":1,"tasks":[]}`)
			return
		}
		_, _ = io.WriteString(w, `{"schema":1,"results":[]}`)
	}))
	defer srv.Close()

	// Leading/trailing whitespace (common in .env files) is trimmed; the token
	// reaches the wire clean and requests are not halted as invalid headers.
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "  tok-trim \t")
	a := newHTTPAdapter(t, httpCfg(), srv.URL)
	if evs := a.Sense(); len(evs) != 0 {
		t.Fatalf("trimmed-token Sense = %+v, want no events", evs)
	}
	if gotAuth != "Bearer tok-trim" {
		t.Fatalf("Authorization = %q, want %q", gotAuth, "Bearer tok-trim")
	}

	// Interior control characters are still rejected (HaltVeto), never sent.
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "tok\nmore")
	aBad := newHTTPAdapter(t, httpCfg(), srv.URL)
	if evs := aBad.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltVeto}) {
		t.Fatalf("control-token Sense = %+v, want HaltVeto", evs)
	}

	// Whitespace-only token means anonymous (no Authorization header).
	gotAuth = "unset"
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "   \t ")
	aEmpty := newHTTPAdapter(t, httpCfg(), srv.URL)
	if evs := aEmpty.Sense(); len(evs) != 0 {
		t.Fatalf("blank-token Sense = %+v, want no events", evs)
	}
	if gotAuth != "" {
		t.Fatalf("blank token sent Authorization = %q, want empty", gotAuth)
	}
}
