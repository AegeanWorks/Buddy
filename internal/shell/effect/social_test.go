package effect_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/effect"
)

func messageReq() core.EffectRequested {
	return core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-message", KindName: "reply", To: "peer-a"}
}

func TestWriteMessageEffectConfinedAndIdempotent(t *testing.T) {
	w := t.TempDir()
	eff := effect.New(w)
	req := messageReq()
	body := "{\"from\":\"buddy\",\"to\":\"peer-a\",\"kind\":\"reply-notice\",\"ref_hash\":\"h\"}\n"
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Type != "write-message" || plan.To != "peer-a" {
		t.Fatalf("plan metadata lost: %+v", plan)
	}
	if !strings.Contains(filepath.ToSlash(plan.Path), "social/outbox/") || !strings.HasSuffix(plan.Path, ".json") {
		t.Fatalf("unexpected message path: %s", plan.Path)
	}
	r1 := eff.Run(req, plan, body)
	if !r1.OK {
		t.Fatalf("first message run failed: %+v", r1)
	}
	if got, err := os.ReadFile(plan.Path); err != nil || string(got) != body {
		t.Fatalf("message body mismatch: %q %v", got, err)
	}
	r2 := eff.Run(req, plan, body)
	if !r2.OK || r2.Hash != r1.Hash {
		t.Fatalf("second message run should be idempotent: %+v", r2)
	}
	if !effect.ArtifactMatchesConfined(w, plan.Path, plan.ContentHash) {
		t.Fatal("outbox artifact should be confined-matching at boot")
	}
	// Tampered plan target must be denied.
	badPlan := plan
	badPlan.To = "peer-b"
	if r := eff.Run(req, badPlan, body); r.OK || !r.Denied {
		t.Fatalf("plan with tampered To must be denied: %+v", r)
	}
	// Invalid/untrusted peer ids are rejected at the sink boundary.
	for _, to := range []string{"", "Peer-A", "../escape", "a/b", strings.Repeat("a", 33)} {
		bad := req
		bad.To = to
		if _, err := eff.Plan(bad, body); err == nil {
			t.Errorf("Plan must reject target %q", to)
		}
	}
	// Outbox is closed: a sibling path inside the outbox but for another id is denied.
	sibling := filepath.Join(filepath.Dir(plan.Path), "e-ffffffffffffffff.json")
	if r := eff.Run(req, core.EffectPlanned{ID: req.ID, Type: req.Type, To: req.To, Path: sibling, ContentHash: plan.ContentHash}, body); r.OK || !r.Denied {
		t.Fatalf("sibling outbox path must be denied: %+v", r)
	}
	// Outside the closed dirs remains denied at boot reconciliation too.
	outside := filepath.Join(t.TempDir(), "e-0123456789abcdef.json")
	if err := os.WriteFile(outside, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, denied := effect.ArtifactCheck(w, outside, plan.ContentHash); m || !denied {
		t.Fatalf("outside path must be denied: matched=%v denied=%v", m, denied)
	}
}

func TestLeaseSymlinkIsNotTrustedAndCannotBeReserved(t *testing.T) {
	stateDir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := effect.LeaseDir(stateDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	id := "e-0123456789abcdef"
	if err := os.Symlink(outside, filepath.Join(dir, id+".lease")); err != nil {
		t.Skip("symlink not permitted on this platform:", err)
	}
	if effect.LeaseExists(stateDir, id) {
		t.Fatal("symlink lease must not count as a held lease")
	}
	if err := effect.ReserveLease(stateDir, id, time.Now(), time.Minute); err == nil {
		t.Fatal("reserving over a planted symlink lease must be refused")
	}
}

func TestWriteMessageRefusesLinkedSocialDir(t *testing.T) {
	w := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(w, "social")); err != nil {
		t.Skip("symlink not permitted on this platform:", err)
	}
	eff := effect.New(w)
	if _, err := eff.Plan(messageReq(), "body"); err == nil || !effect.IsDenied(err) {
		t.Fatalf("linked social dir must be denied, got %v", err)
	}
}
