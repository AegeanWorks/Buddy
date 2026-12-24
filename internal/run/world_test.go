package run_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"buddy/internal/boot"
	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
	worldpkg "buddy/internal/shell/worldadapter"
)

func worldHarness(t *testing.T) (*harness, worldpkg.Adapter) {
	t.Helper()
	h := newHarness(t)
	h.cfg.WorldAdapter = config.WorldAdapterWorkspace
	h.sess.Cfg = h.cfg
	a, err := worldpkg.ForConfig(h.cfg, h.world)
	if err != nil || a == nil {
		t.Fatalf("ForConfig(workspace) = %v, %v", a, err)
	}
	if err := a.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	return h, a
}

func TestRunnerWorkspaceObserveActFeedbackLoop(t *testing.T) {
	h, _ := worldHarness(t)
	inbox := filepath.Join(h.world, "workspace", "inbox")
	results := filepath.Join(h.world, "workspace", "results")
	requests := filepath.Join(h.world, "workspace", "requests")

	// Untrusted task envelope: its id/ref text must never be copied outbound.
	taskBytes := []byte(`{"schema":1,"id":"task-secret-id","ref":"private-ref"}`)
	if err := os.WriteFile(filepath.Join(inbox, "task.json"), taskBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.runner()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	sum := sha256.Sum256(taskBytes)
	taskHash := hex.EncodeToString(sum[:])

	// Action: exactly one closed request artifact with matching hash and no
	// untrusted task text.
	entries, err := os.ReadDir(requests)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasSuffix(entries[0].Name(), ".json") {
		t.Fatalf("requests dir = %v, want one .json artifact", entries)
	}
	reqID := strings.TrimSuffix(entries[0].Name(), ".json")
	if !core.ValidEffectID(reqID) {
		t.Fatalf("request artifact name %q is not a valid effect id", entries[0].Name())
	}
	body, err := os.ReadFile(filepath.Join(requests, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "task-secret-id") || strings.Contains(string(body), "private-ref") {
		t.Fatalf("untrusted task text leaked into outbound request: %s", body)
	}
	var reqWire struct {
		Schema   int    `json:"schema"`
		Kind     string `json:"kind"`
		ID       string `json:"id"`
		From     string `json:"from"`
		TaskHash string `json:"task_hash"`
		Ts       string `json:"ts"`
	}
	if err := json.Unmarshal(body, &reqWire); err != nil {
		t.Fatalf("request body JSON: %v\n%s", err, body)
	}
	if reqWire.Schema != 1 || reqWire.Kind != "workspace-request" || reqWire.ID != reqID ||
		reqWire.From != "buddy-test" || reqWire.TaskHash != taskHash || reqWire.Ts == "" {
		t.Fatalf("request body = %+v", reqWire)
	}
	if h.sess.St.World == nil || h.sess.St.World.Submitted != 1 || len(h.sess.St.World.Pending) != 1 ||
		h.sess.St.World.Pending[0] != (core.WorldPending{ID: reqID, TaskHash: taskHash}) {
		t.Fatalf("state after request = %+v", h.sess.St.World)
	}
	if h.sess.St.JournalCount != 0 {
		t.Fatalf("world request incremented journals: %d", h.sess.St.JournalCount)
	}

	// Log carries the full closed chain.
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	var sawPerceived, sawCommitted, sawReq, sawPlan, sawDone bool
	for _, rec := range recs {
		switch ev := rec.Event.(type) {
		case core.Perceived:
			if ev.Source == core.WorldSourceWorkspace && ev.Hash == taskHash {
				sawPerceived = true
			}
		case core.Committed:
			if ev.Action == core.ActionNoticed && ev.Target == taskHash {
				sawCommitted = true
			}
		case core.EffectRequested:
			if ev.Type == core.WorldEffectRequest && ev.ID == reqID && ev.TaskHash == taskHash && ev.KindName == "noticed" {
				sawReq = true
			}
		case core.EffectPlanned:
			if ev.Type == core.WorldEffectRequest && ev.ID == reqID && ev.TaskHash == taskHash {
				sawPlan = true
			}
		case core.EffectDone:
			if ev.Type == core.WorldEffectRequest && ev.ID == reqID && ev.TaskHash == taskHash && ev.OK {
				sawDone = true
			}
		}
	}
	if !sawPerceived || !sawCommitted || !sawReq || !sawPlan || !sawDone {
		t.Fatalf("missing world chain events: perceived=%v committed=%v requested=%v planned=%v done=%v",
			sawPerceived, sawCommitted, sawReq, sawPlan, sawDone)
	}

	// Feedback: an external worker answers the request.
	resultBytes := []byte(`{"schema":1,"request_id":"` + reqID + `","task_hash":"` + taskHash + `","ok":true,"code":"done"}`)
	if err := os.WriteFile(filepath.Join(results, "answer.json"), resultBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(500 * time.Millisecond)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 2 (feedback): %v", err)
	}
	ws := h.sess.St.World
	if ws == nil || ws.Results != 1 || ws.OK != 1 || ws.Failed != 0 || ws.LastResultCode != "done" || len(ws.Pending) != 0 {
		t.Fatalf("state after matched result = %+v", ws)
	}

	// A forged/unmatched result is logged as an event but is a state no-op.
	forged := []byte(`{"schema":1,"request_id":"e-0000000000000000","task_hash":"` + taskHash + `","ok":false,"code":"busy"}`)
	if err := os.WriteFile(filepath.Join(results, "forged.json"), forged, 0o644); err != nil {
		t.Fatal(err)
	}
	h.clk.Advance(500 * time.Millisecond)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 3 (forged result): %v", err)
	}
	if !reflect.DeepEqual(h.sess.St.World, ws) {
		t.Fatalf("forged result changed world state:\nbefore=%+v\nafter=%+v", ws, h.sess.St.World)
	}

	// Replay equality: folding the complete persisted log reproduces live state.
	if err := h.store.Sync(); err != nil {
		t.Fatal(err)
	}
	recs, err = store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	events := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		events = append(events, rec.Event)
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), events)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatalf("replay diverged from live state:\nreplay=%+v\nlive=%+v", replayed, h.sess.St)
	}
	if replayed.World == nil || replayed.World.Results != 1 || replayed.World.OK != 1 {
		t.Fatalf("replayed world state = %+v", replayed.World)
	}
}

func TestRunnerWorkspaceMalformedResultHaltsAndQuarantines(t *testing.T) {
	h, _ := worldHarness(t)
	results := filepath.Join(h.world, "workspace", "results")
	if err := os.WriteFile(filepath.Join(results, "bad.json"), []byte(`{"schema":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.runner()
	err := r.Tick(h.clk.Now())
	if err == nil || !strings.Contains(err.Error(), "halted") {
		t.Fatalf("tick with malformed result error = %v, want halt", err)
	}
	if h.sess.St.Mode != core.ModeHalt {
		t.Fatalf("malformed result did not halt: mode=%v", h.sess.St.Mode)
	}
	if _, statErr := os.Stat(filepath.Join(h.world, "workspace", "quarantine", "bad.json")); statErr != nil {
		t.Fatalf("malformed result not quarantined: %v", statErr)
	}
}

func TestRunnerWorkspaceDisabledIgnoresWorkspaceChannels(t *testing.T) {
	h := newHarness(t)
	// Even if a stale workspace layout exists, a disabled adapter senses nothing.
	inbox := filepath.Join(h.world, "workspace", "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "task.json"), []byte(`{"schema":1,"id":"task-001"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	r := h.runner()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if h.sess.St.World != nil {
		t.Fatalf("disabled adapter created world state: %+v", h.sess.St.World)
	}
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		switch ev := rec.Event.(type) {
		case core.Perceived:
			if ev.Source == core.WorldSourceWorkspace {
				t.Fatalf("disabled adapter sensed workspace task: %+v", ev)
			}
		case core.EffectRequested:
			if ev.Type == core.WorldEffectRequest {
				t.Fatalf("disabled adapter requested world effect: %+v", ev)
			}
		}
	}
}

func TestRunnerWorkspaceBootRecoveryCarriesTaskHashIntoPending(t *testing.T) {
	// A crash after EffectPlanned but before EffectDone is reconciled at boot
	// with the artifact hash; boot's recovered EffectDone must carry TaskHash so
	// the folded pending request can still match the worker's later result.
	h, _ := worldHarness(t)
	// Seed a planned world-request whose artifact exists on disk.
	reqID := "e-0123456789abcdef"
	taskHash := strings.Repeat("a", 64)
	body := `{"schema":1,"kind":"workspace-request","id":"` + reqID + `","from":"buddy-test","task_hash":"` + taskHash + `","ts":"2026-01-02T03:04:05Z"}` + "\n"
	requests := filepath.Join(h.world, "workspace", "requests")
	artifactPath := filepath.Join(requests, reqID+".json")
	if err := os.WriteFile(artifactPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	b := sha256.Sum256([]byte(body))
	contentHash := hex.EncodeToString(b[:])
	// Build the pre-crash events and fold them to get the config hash.
	cfgHash, err := h.cfg.Hash()
	if err != nil {
		t.Fatal(err)
	}
	evs := []core.Event{
		core.Genesis{OrganismID: "buddy-test", SoftIdentity: "curious", ConfigHash: cfgHash},
		core.EffectRequested{ID: reqID, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: taskHash},
		core.EffectPlanned{ID: reqID, Type: core.WorldEffectRequest, Path: artifactPath, ContentHash: contentHash, TaskHash: taskHash},
	}
	// Boot reconciliation accepts the adapter's request dir and recovers the plan.
	rec := boot.RecoverOrphansEx(evs, func(path, hash string) (bool, bool) {
		return effect.ArtifactCheckWith(h.world, path, hash, worldpkg.ArtifactDirsFor(h.cfg))
	}, nil)
	if len(rec.Events) != 1 {
		t.Fatalf("recovery events = %+v, want one recovered EffectDone", rec.Events)
	}
	done, ok := rec.Events[0].(core.EffectDone)
	if !ok || !done.OK || done.Type != core.WorldEffectRequest || done.TaskHash != taskHash || done.ID != reqID {
		t.Fatalf("recovered EffectDone = %+v", rec.Events[0])
	}
	all := append(evs, rec.Events...)
	st, _, _ := core.Reduce(h.cfg, core.NewState(), all)
	ws := st.World
	if ws == nil || ws.Submitted != 1 || len(ws.Pending) != 1 ||
		ws.Pending[0] != (core.WorldPending{ID: reqID, TaskHash: taskHash}) {
		t.Fatalf("recovered pending state = %+v", ws)
	}
	// The worker's later result now matches the recovered pending request.
	matched, _, _ := core.Reduce(h.cfg, st, []core.Event{core.WorldResult{RequestID: reqID, TaskHash: taskHash, OK: true, Code: "done"}})
	if matched.World == nil || matched.World.Results != 1 || matched.World.OK != 1 || len(matched.World.Pending) != 0 {
		t.Fatalf("result after boot recovery = %+v", matched.World)
	}
}

func TestRunnerHTTPWorldObserveActFeedback(t *testing.T) {
	var mu sync.Mutex
	var postCount int
	var gotID, gotKey, gotTaskHash, gotKind string
	tasksBody := `{"schema":1,"tasks":[{"schema":1,"id":"task-1","ref":"r1"}]}`
	resultsBody := `{"schema":1,"results":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/tasks":
			_, _ = io.WriteString(w, tasksBody)
		case r.Method == http.MethodGet && r.URL.Path == "/results":
			mu.Lock()
			body := resultsBody
			mu.Unlock()
			_, _ = io.WriteString(w, body)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/requests/"):
			raw, _ := io.ReadAll(r.Body)
			var wire struct {
				Kind     string `json:"kind"`
				ID       string `json:"id"`
				TaskHash string `json:"task_hash"`
			}
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Errorf("request body JSON: %v", err)
			}
			mu.Lock()
			postCount++
			gotID, gotKey, gotTaskHash, gotKind = wire.ID, r.Header.Get("Idempotency-Key"), wire.TaskHash, wire.Kind
			resultsBody = `{"schema":1,"results":[{"schema":1,"request_id":"` + wire.ID + `","task_hash":"` + wire.TaskHash + `","ok":true,"code":"done"}]}`
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", srv.URL)
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "")

	h := newHarness(t)
	h.cfg.WorldAdapter = config.WorldAdapterHTTP
	h.sess.Cfg = h.cfg
	r := h.runner()

	// Tick 1: the poll perceives the task, commits the notice and deliberates,
	// so the runner plans an async world-request with the remote synthetic path
	// and POSTs it off the tick loop. SettleAsync drains the completion.
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	if err := r.SettleAsync(h.clk.Now()); err != nil {
		t.Fatalf("settle async: %v", err)
	}
	mu.Lock()
	count, id, key, thash, kind := postCount, gotID, gotKey, gotTaskHash, gotKind
	mu.Unlock()
	if count != 1 {
		t.Fatalf("POST count = %d, want 1", count)
	}
	if !core.ValidEffectID(id) || key != id || kind != "http-request" || !core.ValidTaskHash(thash) {
		t.Fatalf("POST seen id=%q key=%q kind=%q task_hash=%q", id, key, kind, thash)
	}
	ws := h.sess.St.World
	if ws == nil || ws.Submitted != 1 || len(ws.Pending) != 1 || ws.Pending[0] != (core.WorldPending{ID: id, TaskHash: thash}) {
		t.Fatalf("world state after request = %+v", ws)
	}
	if h.sess.St.ActiveEffectID != "" {
		t.Fatalf("async effect still active: %q", h.sess.St.ActiveEffectID)
	}
	// Next tick: poll folds the matched result into World state.
	h.clk.Advance(500 * time.Millisecond)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 2: %v", err)
	}
	if err := r.SettleAsync(h.clk.Now()); err != nil {
		t.Fatalf("settle async 2: %v", err)
	}
	ws = h.sess.St.World
	if ws == nil || ws.Results != 1 || ws.OK != 1 || ws.Failed != 0 || ws.LastResultCode != "done" || len(ws.Pending) != 0 {
		t.Fatalf("world state after result = %+v", ws)
	}
	// Full-log replay equals live state; planned path is synthetic/secret-free.
	recs, err := store.ReadAllSequenced(filepath.Join(h.root, "state"))
	if err != nil {
		t.Fatal(err)
	}
	sawPerceived, sawRequested, sawPlanned, sawStarted, sawDone, sawResult := false, false, false, false, false, false
	evs := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		evs = append(evs, rec.Event)
		switch ev := rec.Event.(type) {
		case core.Perceived:
			if ev.Source == core.WorldSourceHTTP && ev.Hash == thash {
				sawPerceived = true
			}
		case core.EffectRequested:
			if ev.Type == core.WorldEffectRequest && ev.ID == id && ev.Delivery == core.DeliveryAsync && ev.TaskHash == thash {
				sawRequested = true
			}
		case core.EffectPlanned:
			if ev.Type == core.WorldEffectRequest && ev.ID == id && ev.Path == "remote:http/"+id && ev.TaskHash == thash {
				sawPlanned = true
			}
		case core.EffectStarted:
			if ev.ID == id {
				sawStarted = true
			}
		case core.EffectDone:
			if ev.ID == id && ev.OK && ev.Type == core.WorldEffectRequest && ev.TaskHash == thash {
				sawDone = true
			}
		case core.WorldResult:
			if ev.RequestID == id && ev.TaskHash == thash && ev.OK && ev.Code == "done" {
				sawResult = true
			}
		}
	}
	if !sawPerceived || !sawRequested || !sawPlanned || !sawStarted || !sawDone || !sawResult {
		t.Fatalf("http log chain missing: perceived=%v requested=%v planned=%v started=%v done=%v result=%v",
			sawPerceived, sawRequested, sawPlanned, sawStarted, sawDone, sawResult)
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatalf("http replay diverged from live state:\nreplay=%+v\nlive=%+v", replayed.World, h.sess.St.World)
	}
}

func TestRunnerHTTPWorldFailureHaltsWithoutRetry(t *testing.T) {
	var mu sync.Mutex
	var postCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/tasks":
			_, _ = io.WriteString(w, `{"schema":1,"tasks":[{"schema":1,"id":"task-fail"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/results":
			_, _ = io.WriteString(w, `{"schema":1,"results":[]}`)
		case r.Method == http.MethodPost:
			mu.Lock()
			postCount++
			mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", srv.URL)
	t.Setenv("BUDDY_WORLD_HTTP_TOKEN", "")

	h := newHarness(t)
	h.cfg.WorldAdapter = config.WorldAdapterHTTP
	h.sess.Cfg = h.cfg
	r := h.runner()
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 1: %v", err)
	}
	h.clk.Advance(500 * time.Millisecond)
	if err := r.Tick(h.clk.Now()); err != nil {
		t.Fatalf("tick 2: %v", err)
	}
	err := r.SettleAsync(h.clk.Now())
	if err == nil || !strings.Contains(err.Error(), "halted") || !strings.Contains(err.Error(), "http-status-500") {
		t.Fatalf("settle failure = %v, want halt with http-status-500", err)
	}
	if h.sess.St.Mode != core.ModeHalt || h.sess.St.ActiveEffectID != "" {
		t.Fatalf("state after failed http effect: mode=%v active=%q", h.sess.St.Mode, h.sess.St.ActiveEffectID)
	}
	mu.Lock()
	count := postCount
	mu.Unlock()
	if count != 1 {
		t.Fatalf("failed http POST retried: count=%d, want 1", count)
	}
	if h.sess.St.World != nil && len(h.sess.St.World.Pending) != 0 {
		t.Fatalf("failed request left pending entries: %+v", h.sess.St.World)
	}
}
