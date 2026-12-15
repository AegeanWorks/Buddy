package effect_test

import (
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
