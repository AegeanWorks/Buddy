package effect_test

import (
	"context"
	"os"
	"testing"

	"buddy/internal/core"
	"buddy/internal/shell/effect"
)

func TestRunContextCanceledBeforeStart(t *testing.T) {
	world := t.TempDir()
	if err := os.MkdirAll(world+"/journal", 0o755); err != nil {
		t.Fatal(err)
	}
	e := effect.New(world)
	req := core.EffectRequested{ID: "e-0000000000000b04", Type: "write-journal", KindName: "self"}
	plan, err := e.Plan(req, "body")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := e.RunContext(ctx, req, plan, "body")
	if res.OK || !res.Canceled || res.Reason != "canceled" {
		t.Fatalf("expected canceled result, got %+v", res)
	}
	if _, err := os.Stat(plan.Path); !os.IsNotExist(err) {
		t.Fatalf("canceled effect must not write artifact, stat err=%v", err)
	}
}
