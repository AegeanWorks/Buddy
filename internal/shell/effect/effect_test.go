package effect_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/shell/effect"
)

func newWorld(t *testing.T) (string, *effect.Effector) {
	t.Helper()
	w := t.TempDir()
	return w, effect.New(w)
}

func validReq() core.EffectRequested {
	return core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal", KindName: "self"}
}

// The sink refuses a non-allowlisted type and a crafted ID (path traversal / other
// names) — the closed effect set is enforced at the boundary, not just in core.
func TestSinkRejectsBadTypeAndID(t *testing.T) {
	_, eff := newWorld(t)
	for _, req := range []core.EffectRequested{
		{ID: "e-0123456789abcdef", Type: "run-command"},
		{ID: "../escape", Type: "write-journal"},
		{ID: "e-0123456789abcde", Type: "write-journal"},   // too short
		{ID: "e-0123456789abcdef0", Type: "write-journal"}, // too long
		{ID: "not-an-id", Type: "write-journal"},
	} {
		if _, err := eff.Plan(req, "body"); err == nil {
			t.Errorf("Plan should reject %+v", req)
		}
	}
}

// Run is idempotent: a second run with the same body/hash is a success and does
// not rewrite the file.
func TestRunIsIdempotent(t *testing.T) {
	w, eff := newWorld(t)
	req := validReq()
	body := "hello journal\n"
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatal(err)
	}
	r1 := eff.Run(req, plan, body)
	if !r1.OK {
		t.Fatalf("first run failed: %+v", r1)
	}
	r2 := eff.Run(req, plan, body)
	if !r2.OK || r2.Hash != r1.Hash {
		t.Fatalf("second run should be idempotent OK: %+v", r2)
	}
	if !effect.ArtifactMatches(plan.Path, plan.ContentHash) {
		t.Fatalf("artifact should match hash after run")
	}
	_ = w
}

// A plan whose path was tampered outside the journal dir is refused by Run.
func TestRunRefusesEscapedPlanPath(t *testing.T) {
	_, eff := newWorld(t)
	req := validReq()
	plan, err := eff.Plan(req, "body")
	if err != nil {
		t.Fatal(err)
	}
	plan.Path = strings.Replace(plan.Path, "journal", "..", 1)
	r := eff.Run(req, plan, "body")
	if r.OK {
		t.Fatalf("Run must refuse a plan path outside journal dir: %+v", r)
	}
}

// A tampered plan (different ID / path / content hash) is refused: it must not
// write another effect's journal or fake idempotency with a foreign hash.
func TestRunRefusesTamperedPlan(t *testing.T) {
	_, eff := newWorld(t)
	req := validReq()
	plan, err := eff.Plan(req, "body")
	if err != nil {
		t.Fatal(err)
	}
	badID := plan
	badID.ID = "e-ffffffffffffffff"
	if r := eff.Run(req, badID, "body"); r.OK || !r.Denied {
		t.Fatalf("mismatched plan ID must be denied: %+v", r)
	}
	badHash := plan
	badHash.ContentHash = strings.Repeat("0", 64)
	if r := eff.Run(req, badHash, "body"); r.OK || !r.Denied {
		t.Fatalf("mismatched content hash must be denied: %+v", r)
	}
	badBody := plan
	if r := eff.Run(req, badBody, "different body"); r.OK || !r.Denied {
		t.Fatalf("plan hash not matching body must be denied: %+v", r)
	}
}

// Existing journal content that differs from the plan hash is a conflict, never
// a silent overwrite.
func TestRunConflictsOnExistingDifferentContent(t *testing.T) {
	_, eff := newWorld(t)
	req := validReq()
	plan, err := eff.Plan(req, "new body")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(plan.Path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plan.Path, []byte("other content"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := eff.Run(req, plan, "new body")
	if r.OK {
		t.Fatalf("conflicting existing journal must not be overwritten: %+v", r)
	}
	after, err := os.ReadFile(plan.Path)
	if err != nil || string(after) != "other content" {
		t.Fatalf("existing journal was modified: %q %v", after, err)
	}
}

// ArtifactMatchesConfined only accepts a plain file directly inside world/journal.
func TestArtifactMatchesConfined(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	jdir := filepath.Join(world, "journal")
	if err := os.MkdirAll(jdir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "journal body"
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	good := filepath.Join(jdir, "e-0123456789abcdef.md")
	if err := os.WriteFile(good, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if !effect.ArtifactMatchesConfined(world, good, hash) {
		t.Fatal("plain journal artifact should match")
	}
	if effect.ArtifactMatchesConfined(world, good, strings.Repeat("0", 64)) {
		t.Fatal("hash mismatch must not match")
	}
	outside := filepath.Join(root, "outside.md")
	if err := os.WriteFile(outside, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if effect.ArtifactMatchesConfined(world, outside, hash) {
		t.Fatal("outside path must be refused")
	}
	sub := filepath.Join(jdir, "sub", "x.md")
	if err := os.MkdirAll(filepath.Dir(sub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sub, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if effect.ArtifactMatchesConfined(world, sub, hash) {
		t.Fatal("nested path must be refused")
	}
	if effect.ArtifactMatchesConfined(world, filepath.Join(jdir, "missing.md"), hash) {
		t.Fatal("missing file must not match")
	}
	link := filepath.Join(jdir, "link.md")
	if err := os.Symlink(outside, link); err == nil {
		if effect.ArtifactMatchesConfined(world, link, hash) {
			t.Fatal("symlink leaf must be refused")
		}
	}
}
