package effect_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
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

func TestSinkMirrorsDeliveryRules(t *testing.T) {
	_, eff := newWorld(t)
	for _, req := range []core.EffectRequested{
		{ID: "e-0123456789abcdef", Type: "write-journal", KindName: "reply", To: "peer-a"},
		{ID: "e-0123456789abcdef", Type: "write-journal", Delivery: core.DeliveryEgress},
		{ID: "e-0123456789abcdef", Type: "write-message", KindName: "reply", To: "peer-a", Delivery: core.DeliveryAsync},
		{ID: "e-0123456789abcdef", Type: "write-message", KindName: "reply", To: "../bad"},
	} {
		if _, err := eff.Plan(req, "body"); err == nil {
			t.Errorf("Plan should reject %+v", req)
		}
	}
}

func TestSweepStaleTempsRemovesOnlyConfinedTempArtifacts(t *testing.T) {
	w := t.TempDir()
	for _, d := range []string{"journal", filepath.Join("social", "outbox")} {
		if err := os.MkdirAll(filepath.Join(w, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	keep := filepath.Join(w, "journal", "keep.md")
	staleJournal := filepath.Join(w, "journal", "e-0123456789abcdef.md.tmp-123")
	staleOutbox := filepath.Join(w, "social", "outbox", "e-0123456789abcdef.json.tmp-456")
	unrelated := filepath.Join(w, "journal", "e-0123456789abcdef.md.tmp-x")
	for _, f := range []string{keep, staleJournal, staleOutbox, unrelated} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := effect.SweepStaleTemps(w); got != 2 {
		t.Fatalf("swept %d stale temps, want 2", got)
	}
	for _, f := range []string{staleJournal, staleOutbox} {
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Fatalf("stale temp not removed: %s err=%v", f, err)
		}
	}
	for _, f := range []string{keep, unrelated} {
		if _, err := os.Stat(f); err != nil {
			t.Fatalf("non-matching file removed: %s err=%v", f, err)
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
	if r.OK || !r.Denied {
		t.Fatalf("Run must refuse (as denial) a plan path outside journal dir: %+v", r)
	}
}

// A plan whose path names a SIBLING effect's journal file (flat inside the journal
// dir but not derived from this request) is refused.
func TestRunRefusesSiblingEffectPath(t *testing.T) {
	_, eff := newWorld(t)
	req := validReq()
	plan, err := eff.Plan(req, "body")
	if err != nil {
		t.Fatal(err)
	}
	plan.Path = filepath.Join(filepath.Dir(plan.Path), "e-ffffffffffffffff.md")
	if r := eff.Run(req, plan, "body"); r.OK || !r.Denied {
		t.Fatalf("sibling effect path must be denied: %+v", r)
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
	if r.OK || !r.Denied {
		t.Fatalf("conflicting existing journal must be denied, not overwritten: %+v", r)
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

// A symlink planted at the plan path must not be trusted as the existing journal:
// Run refuses it as a denial rather than reading bytes outside the world.
func TestRunRefusesSymlinkLeaf(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}
	eff := effect.New(world)
	req := validReq()
	plan, err := eff.Plan(req, "body")
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, plan.Path); err != nil {
		t.Skip("symlinks not permitted on this platform:", err)
	}
	if r := eff.Run(req, plan, "body"); r.OK || !r.Denied {
		t.Fatalf("symlink leaf must be denied, got %+v", r)
	}
}

// A hard link planted at the plan path is refused by Run just like a symlink.
func TestRunRefusesHardLinkLeaf(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}
	eff := effect.New(world)
	req := validReq()
	plan, err := eff.Plan(req, "body")
	if err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("body"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, plan.Path); err != nil {
		t.Skip("hard links not permitted on this platform:", err)
	}
	if r := eff.Run(req, plan, "body"); r.OK || !r.Denied {
		t.Fatalf("hard-link leaf must be denied, got %+v", r)
	}
}

// A hard-linked artifact is refused by ArtifactMatchesConfined (the link count
// guard, not only the symlink check).
func TestArtifactMatchesConfinedRefusesHardLink(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	jdir := filepath.Join(world, "journal")
	if err := os.MkdirAll(jdir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "journal body"
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	outside := filepath.Join(root, "outside.md")
	if err := os.WriteFile(outside, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(jdir, "e-0123456789abcdef.md")
	if err := os.Link(outside, link); err != nil {
		t.Skip("hard links not permitted on this platform:", err)
	}
	if effect.ArtifactMatchesConfined(world, link, hash) {
		t.Fatal("hard-linked artifact must be refused")
	}
}

func TestArtifactCheckRefusesSymlinkedParentAlias(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	jdir := filepath.Join(world, "journal")
	if err := os.MkdirAll(jdir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "alias journal body"
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	name := "e-0123456789abcdef.md"
	if err := os.WriteFile(filepath.Join(jdir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	aliasDir := filepath.Join(world, "journal_link")
	if err := os.Symlink(jdir, aliasDir); err != nil {
		if mk := exec.Command("cmd", "/c", "mklink", "/J", aliasDir, jdir); mk.Run() != nil {
			t.Skip("symlinks/junctions not permitted on this platform:", err)
		}
	}
	matched, denied := effect.ArtifactCheck(world, filepath.Join(aliasDir, name), hash)
	if matched || !denied {
		t.Fatalf("symlinked parent alias must be denied, got matched=%v denied=%v", matched, denied)
	}
}

// A confined check reports DENIED for paths outside/escaping world/journal (even
// if an identically hashed file exists there), and NOT denied for a missing file
// inside the journal: bootrec maps that denial to HaltVeto.
func TestArtifactCheckDeniedClassification(t *testing.T) {
	root := t.TempDir()
	world := filepath.Join(root, "world")
	jdir := filepath.Join(world, "journal")
	if err := os.MkdirAll(jdir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "outside body"
	sum := sha256.Sum256([]byte(body))
	hash := hex.EncodeToString(sum[:])
	// An escaping path whose file exists with matching content.
	escape := filepath.Join(root, "outside.md")
	if err := os.WriteFile(escape, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if matched, denied := effect.ArtifactCheck(world, escape, hash); matched || !denied {
		t.Fatalf("escaping path must be denied, got matched=%v denied=%v", matched, denied)
	}
	// Missing file directly inside the journal: ordinary orphan, not denied.
	missing := filepath.Join(jdir, "e-00000000000000aa.md")
	if matched, denied := effect.ArtifactCheck(world, missing, hash); matched || denied {
		t.Fatalf("missing journal file must not be denied, got matched=%v denied=%v", matched, denied)
	}
	// Matching file in the journal: matched, not denied.
	matchPath := filepath.Join(jdir, "e-00000000000000bb.md")
	if err := os.WriteFile(matchPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if matched, denied := effect.ArtifactCheck(world, matchPath, hash); !matched || denied {
		t.Fatalf("matching journal file must be matched/not denied, got matched=%v denied=%v", matched, denied)
	}
	// Existing journal file with a DIFFERENT hash: not matched, not denied (orphan).
	if matched, denied := effect.ArtifactCheck(world, matchPath, strings.Repeat("0", 64)); matched || denied {
		t.Fatalf("hash-mismatched journal file must be orphan (not denied), got matched=%v denied=%v", matched, denied)
	}
}
