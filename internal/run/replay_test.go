package run_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

// A real runner's live session state must equal the fold of its own log — the
// plan's backbone invariant. Any event the reducer emitted (and the shell logged)
// must also be folded into the live state; otherwise the run drifts from replay.
func TestRunnerLogReplayEqualsSessionState(t *testing.T) {
	h := newHarness(t)
	r := h.runner()

	for i := 0; i < 4000; i++ {
		if i == 100 || i == 1500 {
			name := filepath.Join(h.world, "inbox", fmt.Sprintf("n%d.txt", i))
			if err := os.WriteFile(name, []byte("a new thing"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}

	recs, err := store.ReadSequenced(filepath.Join(h.root, "state", "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, r := range recs {
		evs = append(evs, r.Event)
	}
	replayed, _, _ := core.Reduce(h.cfg, core.NewState(), evs)

	if !reflect.DeepEqual(replayed, h.sess.St) {
		t.Fatalf("live state differs from replay of its own log\n live=%+v\n replay=%+v", h.sess.St, replayed)
	}
}
