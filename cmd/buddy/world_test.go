package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/store"
	worldpkg "buddy/internal/shell/worldadapter"
)

func TestInitWorkspaceAdapterCreatesLayoutAndConfig(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "workspace"}); err != nil {
		t.Fatalf("init workspace: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorldAdapter != config.WorldAdapterWorkspace {
		t.Fatalf("config WorldAdapter = %q", cfg.WorldAdapter)
	}
	for _, parts := range [][]string{{"workspace", "inbox"}, {"workspace", "results"}, {"workspace", "requests"}, {"workspace", "quarantine"}} {
		fi, serr := os.Stat(filepath.Join(append([]string{world}, parts...)...))
		if serr != nil || !fi.IsDir() {
			t.Fatalf("missing adapter layout %v: %v", parts, serr)
		}
	}
	// Config hash is bound into Genesis.
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	cfgHash, err := cfg.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 || recs[0].Event.(core.Genesis).ConfigHash != cfgHash {
		t.Fatalf("Genesis config hash mismatch: %+v", recs)
	}

	// Repeat init without adapter flags is idempotent and side-effect free.
	out, err := captureCLI(t, func() error { return doInit([]string{"-dir", state, "-world", world}) })
	if err != nil || !strings.Contains(out, "already initialized") {
		t.Fatalf("repeat init = %q, %v", out, err)
	}
	// Enabling the adapter on an existing organism is refused as immutable config.
	for _, flags := range [][]string{
		{"-dir", state, "-world", world, "-world-adapter", "workspace"},
		{"-dir", state, "-world", world, "-habitat"},
	} {
		err := doInit(flags)
		if err == nil || !strings.Contains(err.Error(), "immutable") {
			t.Fatalf("init %v on existing organism error = %v, want immutable refusal", flags, err)
		}
	}
	// Unknown adapter names are usage errors.
	var ue usageError
	if err := doInit([]string{"-dir", filepath.Join(dir, "s2"), "-world", filepath.Join(dir, "w2"), "-world-adapter", "bogus"}); err == nil || !errors.As(err, &ue) {
		t.Fatalf("unknown adapter error = %v, want usage error", err)
	}
}

func TestInitDefaultOmitsWorkspaceLayout(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(world, "workspace")); !os.IsNotExist(err) {
		t.Fatalf("default init created workspace adapter dirs: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.WorldAdapter != "" {
		t.Fatalf("default config WorldAdapter = %q", cfg.WorldAdapter)
	}
}

func TestStatusSimulateSelfNarrativeWorldSurfaces(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "workspace"}); err != nil {
		t.Fatal(err)
	}
	taskBytes := []byte(`{"schema":1,"id":"task-001","ref":"demo"}`)
	if err := os.WriteFile(filepath.Join(world, "workspace", "inbox", "task.json"), taskBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	simOut, err := captureCLI(t, func() error {
		return doSimulate([]string{"-dir", state, "-world", world, "-n", "2", "-dt", "500"})
	})
	if err != nil {
		t.Fatalf("simulate: %v\n%s", err, simOut)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(simOut), &summary); err != nil {
		t.Fatalf("simulate output not JSON: %v\n%s", err, simOut)
	}
	wmap, ok := summary["world"].(map[string]any)
	if !ok {
		t.Fatalf("simulate summary missing world: %s", simOut)
	}
	if wmap["adapter"] != "workspace" || wmap["submitted"].(float64) != 1 || wmap["pending"].(float64) != 1 ||
		wmap["results"].(float64) != 0 || wmap["last_code"] != "" {
		t.Fatalf("simulate world summary = %+v", wmap)
	}
	// One request artifact was written for the task.
	reqEntries, err := os.ReadDir(filepath.Join(world, "workspace", "requests"))
	if err != nil || len(reqEntries) != 1 {
		t.Fatalf("request artifacts = %v, %v", reqEntries, err)
	}
	reqID := strings.TrimSuffix(reqEntries[0].Name(), ".json")
	reqBody, err := os.ReadFile(filepath.Join(world, "workspace", "requests", reqEntries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var reqWire struct {
		TaskHash string `json:"task_hash"`
	}
	if err := json.Unmarshal(reqBody, &reqWire); err != nil {
		t.Fatal(err)
	}
	if reqWire.TaskHash == "" {
		t.Fatalf("request artifact missing task_hash: %s", reqBody)
	}

	status, err := captureCLI(t, func() error { return doStatus([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !strings.Contains(status, "world = adapter=workspace pending=1 queued=0 submitted=1 results=0 ok=0 failed=0 last_code=none") {
		t.Fatalf("status missing world line:\n%s", status)
	}
	if !strings.Contains(status, `"world"`) || !strings.Contains(status, `"submitted": 1`) ||
		!strings.Contains(status, `"world_adapter": "workspace"`) {
		t.Fatalf("status JSON missing world state/adapter:\n%s", status)
	}
	self, err := captureCLI(t, func() error { return doSelf([]string{"-dir", state, "-world", world}) })
	if err != nil || !strings.Contains(self, "world: adapter=workspace submitted=1 results=0 ok=0 failed=0 pending=1 queued=0 last_code=none") {
		t.Fatalf("self missing world line (err=%v):\n%s", err, self)
	}
	narr, err := captureCLI(t, func() error { return doNarrative([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatalf("narrative: %v\n%s", err, narr)
	}
	if !strings.Contains(narr, "I sent 1 workspace request(s) to the outside world and received 0 result(s)") ||
		!strings.Contains(narr, "1 request(s) await a result") {
		t.Fatalf("narrative missing world claim:\n%s", narr)
	}

	// External worker answers; the next tick folds the matched result.
	resultBytes := []byte(`{"schema":1,"request_id":"` + reqID + `","task_hash":"` + reqWire.TaskHash + `","ok":true,"code":"done"}`)
	if err := os.WriteFile(filepath.Join(world, "workspace", "results", "answer.json"), resultBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := captureCLI(t, func() error {
		return doSimulate([]string{"-dir", state, "-world", world, "-n", "1", "-dt", "500"})
	}); err != nil {
		t.Fatalf("simulate feedback: %v", err)
	}
	status, err = captureCLI(t, func() error { return doStatus([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "world = adapter=workspace pending=0 queued=0 submitted=1 results=1 ok=1 failed=0 last_code=done") {
		t.Fatalf("status missing folded result:\n%s", status)
	}
	self, err = captureCLI(t, func() error { return doSelf([]string{"-dir", state, "-world", world}) })
	if err != nil || !strings.Contains(self, "world: adapter=workspace submitted=1 results=1 ok=1 failed=0 pending=0 queued=0 last_code=done") {
		t.Fatalf("self after result (err=%v):\n%s", err, self)
	}
	narr, err = captureCLI(t, func() error { return doNarrative([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatalf("narrative after result: %v\n%s", err, narr)
	}
	if !strings.Contains(narr, "received 1 result(s) (1 ok, 0 failed)") || !strings.Contains(narr, "my last result code is done") {
		t.Fatalf("narrative missing result claim:\n%s", narr)
	}
}

func TestSimulateWorkspaceMalformedEnvelopeHalts(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "workspace"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(world, "workspace", "inbox", "bad.json"), []byte(`{"schema":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	err := doSimulate([]string{"-dir", state, "-world", world, "-n", "1", "-dt", "500"})
	if err == nil || !strings.Contains(err.Error(), "halted: caps") {
		t.Fatalf("simulate malformed envelope error = %v, want halted: caps", err)
	}
	if _, statErr := os.Stat(filepath.Join(world, "workspace", "quarantine", "bad.json")); statErr != nil {
		t.Fatalf("malformed envelope not quarantined: %v", statErr)
	}
}

func TestWorkspaceBootRecoveryOfPlannedRequest(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-world-adapter", "workspace"}); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	gen := recs[0].Event.(core.Genesis)
	adapter, err := worldpkg.ForConfig(cfg, world)
	if err != nil || adapter == nil {
		t.Fatalf("ForConfig(workspace) = %v, %v", adapter, err)
	}
	reqID := "e-0badf00d01234567"
	taskHash := strings.Repeat("c", 64)
	req := core.EffectRequested{ID: reqID, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: taskHash}
	body, err := adapter.RenderRequest(req, gen.OrganismID, "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatal(err)
	}
	artifactPath := filepath.Join(world, "workspace", "requests", reqID+".json")
	if err := os.WriteFile(artifactPath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	plan := core.EffectPlanned{
		ID:          reqID,
		Type:        core.WorldEffectRequest,
		Path:        artifactPath,
		ContentHash: hex.EncodeToString(sum[:]),
		TaskHash:    taskHash,
	}
	// Simulate a crash after EffectPlanned was logged and the artifact was
	// written, before EffectDone could be appended.
	s, evs, err := store.Open(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 {
		t.Fatalf("pre-crash events = %d, want genesis only", len(evs))
	}
	if err := s.AppendGroup([]core.Event{req, plan}, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// A write-path command reconciles the orphan by hash against the adapter's
	// request dir (not just journal/social outbox).
	out, err := captureCLI(t, func() error {
		return doSimulate([]string{"-dir", state, "-world", world, "-n", "0"})
	})
	if err != nil {
		t.Fatalf("simulate after crash: %v\n%s", err, out)
	}
	recs, err = store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	var recovered *core.EffectDone
	for _, r := range recs {
		if d, ok := r.Event.(core.EffectDone); ok && d.ID == reqID {
			d := d
			recovered = &d
		}
	}
	if recovered == nil || !recovered.OK || recovered.Reason != "recovered" ||
		recovered.Type != core.WorldEffectRequest || recovered.TaskHash != taskHash {
		t.Fatalf("boot recovery EffectDone = %+v", recovered)
	}
	status, err := captureCLI(t, func() error { return doStatus([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "world = adapter=workspace pending=1 queued=0 submitted=1 results=0") {
		t.Fatalf("status after boot recovery:\n%s", status)
	}

	// The worker's later result still matches the recovered pending request.
	resultBytes := []byte(`{"schema":1,"request_id":"` + reqID + `","task_hash":"` + taskHash + `","ok":true,"code":"done"}`)
	if err := os.WriteFile(filepath.Join(world, "workspace", "results", "answer.json"), resultBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := captureCLI(t, func() error {
		return doSimulate([]string{"-dir", state, "-world", world, "-n", "1", "-dt", "500"})
	}); err != nil {
		t.Fatalf("simulate result: %v\n%s", err, out)
	}
	status, err = captureCLI(t, func() error { return doStatus([]string{"-dir", state, "-world", world}) })
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "world = adapter=workspace pending=0 queued=0 submitted=1 results=1 ok=1 failed=0 last_code=done") {
		t.Fatalf("status after recovered request result:\n%s", status)
	}
}

func TestStatusStateForJSONInvalidWorldStripped(t *testing.T) {
	st := core.NewState()
	st.World = &core.WorldState{Pending: []core.WorldPending{{ID: "bad", TaskHash: "short"}}}
	view, invalid := statusStateForJSON(st)
	if !invalid || view.World != nil {
		t.Fatalf("invalid world view = %+v invalid=%v", view.World, invalid)
	}
	b, err := json.MarshalIndent(map[string]any{"state": view, "world_invalid": invalid}, "", "  ")
	if err != nil || strings.Contains(string(b), `"world"`) {
		t.Fatalf("invalid world status JSON: err=%v body=%s", err, b)
	}
	valid := core.NewState()
	valid.World = &core.WorldState{Submitted: 2, Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: strings.Repeat("a", 64)}}}
	view, invalid = statusStateForJSON(valid)
	if invalid || view.World == nil {
		t.Fatal("valid world was stripped from status JSON state")
	}
}

func TestWorldLayoutHelperMatchesAdapterDirs(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	if dirs := worldpkg.ArtifactDirsFor(cfg); len(dirs) != 1 || len(dirs[0]) != 2 || dirs[0][0] != "workspace" || dirs[0][1] != "requests" {
		t.Fatalf("ArtifactDirsFor = %v", dirs)
	}
}
