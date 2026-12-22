package selfmodel_test

import (
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/selfmodel"
)

func TestRenderWorld(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-w", SoftIdentity: "curious"}})
	f := selfmodel.Describe(cfg, st, 2)
	if !f.WorldEnabled || f.WorldSubmitted != 0 || f.WorldPending != 0 {
		t.Fatalf("world facts before activity = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "world: adapter=workspace submitted=0 results=0 ok=0 failed=0 pending=0 queued=0 last_code=none") {
		t.Fatalf("world render missing baseline line:\n%s", out)
	}

	hash := strings.Repeat("a", 64)
	st.World = &core.WorldState{
		Submitted:      2,
		Results:        1,
		OK:             1,
		LastResultCode: "done",
		Pending:        []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: hash}},
		Queued:         []string{strings.Repeat("b", 64)},
	}
	f = selfmodel.Describe(cfg, st, 5)
	if f.WorldSubmitted != 2 || f.WorldResults != 1 || f.WorldOK != 1 || f.WorldFailed != 0 ||
		f.WorldPending != 1 || f.WorldQueued != 1 || f.WorldLastResult != "done" || f.WorldInvalid {
		t.Fatalf("world facts = %+v", f)
	}
	out = selfmodel.Render(f, cfg)
	if !strings.Contains(out, "world: adapter=workspace submitted=2 results=1 ok=1 failed=0 pending=1 queued=1 last_code=done") {
		t.Fatalf("world render missing activity line:\n%s", out)
	}

	off := selfmodel.Render(selfmodel.Describe(config.Default(), core.NewState(), 1), config.Default())
	if strings.Contains(off, "world:") {
		t.Fatalf("disabled world adapter rendered a world line:\n%s", off)
	}
}

func TestRenderInvalidWorld(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{core.Genesis{OrganismID: "buddy-w", SoftIdentity: "curious"}})
	st.World = &core.WorldState{Pending: []core.WorldPending{{ID: "bad", TaskHash: "short"}}}
	f := selfmodel.Describe(cfg, st, 2)
	if !f.WorldInvalid {
		t.Fatalf("invalid world facts = %+v", f)
	}
	out := selfmodel.Render(f, cfg)
	if !strings.Contains(out, "world: invalid") || strings.Contains(out, "submitted=") {
		t.Fatalf("invalid world render not guarded:\n%s", out)
	}
}
