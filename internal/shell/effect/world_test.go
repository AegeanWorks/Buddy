package effect_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/safety"
	"buddy/internal/shell/worldadapter"
)

func worldRequestSetup(t *testing.T) (string, config.Config, worldadapter.Adapter, *effect.Effector) {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	a, err := worldadapter.ForConfig(cfg, dir)
	if err != nil || a == nil {
		t.Fatalf("ForConfig(workspace) = %v, %v", a, err)
	}
	if err := a.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	return dir, cfg, a, effect.NewWithAdapter(dir, a)
}

func artifactDirs(a worldadapter.Adapter) [][]string {
	if fa, ok := a.(worldadapter.FileAdapter); ok {
		return fa.ArtifactDirs()
	}
	return nil
}

func worldReq(id, hash string) core.EffectRequested {
	return core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: hash}
}

func TestWorldRequestEffectPlanRunAndIdempotency(t *testing.T) {
	dir, _, a, eff := worldRequestSetup(t)
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	req := worldReq(id, hash)
	body, err := a.RenderRequest(req, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatalf("RenderRequest: %v", err)
	}
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	wantDir, err := filepath.EvalSymlinks(filepath.Join(dir, "workspace", "requests"))
	if err != nil {
		t.Fatal(err)
	}
	wantPath := filepath.Join(wantDir, id+".json")
	if filepath.Clean(plan.Path) != filepath.Clean(wantPath) {
		t.Fatalf("plan path = %s, want %s", plan.Path, wantPath)
	}
	if plan.ID != id || plan.Type != core.WorldEffectRequest || plan.TaskHash != hash || plan.To != "" {
		t.Fatalf("plan metadata = %+v", plan)
	}
	sum := sha256.Sum256([]byte(body))
	if plan.ContentHash != hex.EncodeToString(sum[:]) {
		t.Fatalf("plan content hash mismatch")
	}
	res := eff.Run(req, plan, body)
	if !res.OK || res.Hash != plan.ContentHash || res.Path != plan.Path {
		t.Fatalf("Run = %+v", res)
	}
	got, err := os.ReadFile(plan.Path)
	if err != nil || string(got) != body {
		t.Fatalf("artifact body = %q, %v; want %q", got, err, body)
	}
	// Idempotent re-run: same bytes accepted without clobbering.
	if again := eff.Run(req, plan, body); !again.OK {
		t.Fatalf("idempotent rerun = %+v", again)
	}
	// A tampered plan carrying a different task hash is denied.
	tampered := plan
	tampered.TaskHash = strings.Repeat("b", 64)
	if r := eff.RunContext(t.Context(), req, tampered, body); r.OK || !r.Denied {
		t.Fatalf("tampered TaskHash plan = %+v", r)
	}
	// A different body for the same request is denied by content-hash check.
	if r := eff.Run(req, plan, body+" "); r.OK || !r.Denied {
		t.Fatalf("mismatched body plan = %+v", r)
	}
}

func TestWorldRequestEffectRequiresMatchingAdapter(t *testing.T) {
	dir := t.TempDir()
	hash := strings.Repeat("a", 64)
	req := worldReq("e-0123456789abcdef", hash)
	plain := effect.New(dir)
	if _, err := plain.Plan(req, "body"); err == nil || !effect.IsDenied(err) {
		t.Fatalf("Plan without adapter err = %v, want denial", err)
	}
	if r := plain.Run(req, core.EffectPlanned{ID: req.ID, Type: req.Type, Path: filepath.Join(dir, "x")}, "body"); r.OK || !r.Denied {
		t.Fatalf("Run without adapter = %+v", r)
	}
	nilAdapter := effect.NewWithAdapter(dir, nil)
	if _, err := nilAdapter.Plan(req, "body"); err == nil || !effect.IsDenied(err) {
		t.Fatalf("Plan with nil adapter err = %v, want denial", err)
	}

	_, _, _, eff := worldRequestSetup(t)
	bad := []core.EffectRequested{
		{ID: req.ID, Type: core.WorldEffectRequest, To: "peer-a", TaskHash: hash},
		{ID: req.ID, Type: core.WorldEffectRequest, Delivery: core.DeliveryAsync, TaskHash: hash},
		{ID: req.ID, Type: core.WorldEffectRequest, TaskHash: "bad"},
		{ID: "bad", Type: core.WorldEffectRequest, TaskHash: hash},
	}
	for _, r := range bad {
		if _, err := eff.Plan(r, "body"); err == nil || !effect.IsDenied(err) {
			t.Fatalf("Plan accepted invalid %+v: %v", r, err)
		}
	}
	// Built-in types still work through the adapter-enabled sink.
	jreq := core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal", KindName: "self"}
	if plan, err := eff.Plan(jreq, "journal\n"); err != nil || !strings.HasSuffix(plan.Path, ".md") {
		t.Fatalf("write-journal with adapter = %+v, %v", plan, err)
	}
}

func TestWorldRequestArtifactCheckWithAndSweep(t *testing.T) {
	dir, _, a, eff := worldRequestSetup(t)
	id := "e-0123456789abcdef"
	req := worldReq(id, strings.Repeat("a", 64))
	body, err := a.RenderRequest(req, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatal(err)
	}
	if res := eff.Run(req, plan, body); !res.OK {
		t.Fatalf("Run = %+v", res)
	}
	if matched, denied := effect.ArtifactCheck(dir, plan.Path, plan.ContentHash); matched || !denied {
		t.Fatalf("ArtifactCheck without adapter dirs = matched=%v denied=%v, want denied", matched, denied)
	}
	if matched, denied := effect.ArtifactCheckWith(dir, plan.Path, plan.ContentHash, artifactDirs(a)); !matched || denied {
		t.Fatalf("ArtifactCheckWith adapter dirs = matched=%v denied=%v", matched, denied)
	}
	if matched, denied := effect.ArtifactCheckWith(dir, plan.Path, strings.Repeat("0", 64), artifactDirs(a)); matched || denied {
		t.Fatalf("ArtifactCheckWith wrong hash = matched=%v denied=%v", matched, denied)
	}
	escape := filepath.Join(dir, "workspace", "requests", "..", "..", "secret.json")
	if matched, denied := effect.ArtifactCheckWith(dir, escape, plan.ContentHash, artifactDirs(a)); matched || !denied {
		t.Fatalf("ArtifactCheckWith traversal = matched=%v denied=%v, want denied", matched, denied)
	}
	if matched, denied := effect.ArtifactCheckWith(dir, filepath.Join(dir, "other", id+".json"), plan.ContentHash, artifactDirs(a)); matched || !denied {
		t.Fatalf("ArtifactCheckWith outside dir = matched=%v denied=%v, want denied", matched, denied)
	}

	tmp := filepath.Join(dir, "workspace", "requests", id+".json.tmp-12345")
	if err := os.WriteFile(tmp, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n := effect.SweepStaleTemps(dir); n != 0 {
		t.Fatalf("SweepStaleTemps without extra dirs cleaned %d", n)
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("default sweep removed workspace temp: %v", err)
	}
	if n := effect.SweepStaleTempsFor(dir, artifactDirs(a)); n != 1 {
		t.Fatalf("SweepStaleTempsFor cleaned %d, want 1", n)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("workspace temp survived sweep: %v", err)
	}
}

func TestWorldRequestGovernorAllowlist(t *testing.T) {
	hash := strings.Repeat("a", 64)
	req := worldReq("e-0123456789abcdef", hash)
	now := time.Unix(1_700_000_000, 0)
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	if err := safety.New(cfg, now).Allow(req, now); err != nil {
		t.Fatalf("workspace governor rejected world-request: %v", err)
	}
	// Same cfg without the adapter must deny world-request.
	if err := safety.New(config.Default(), now).Allow(req, now); err == nil {
		t.Fatal("governor allowed world-request without the workspace adapter")
	}
	bad := []core.EffectRequested{
		{ID: req.ID, Type: core.WorldEffectRequest, To: "peer-a", TaskHash: hash},
		{ID: req.ID, Type: core.WorldEffectRequest, Delivery: core.DeliveryAsync, TaskHash: hash},
		{ID: req.ID, Type: core.WorldEffectRequest, TaskHash: "short"},
	}
	for _, r := range bad {
		if err := safety.New(cfg, now).Allow(r, now); err == nil {
			t.Fatalf("governor allowed %+v", r)
		}
	}
}
