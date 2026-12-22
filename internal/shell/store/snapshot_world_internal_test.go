package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/core"
)

func TestSnapshotRoundTripsValidWorld(t *testing.T) {
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	w := &core.WorldState{
		Submitted:      3,
		Results:        2,
		OK:             1,
		Failed:         1,
		LastResultCode: "done",
		Pending:        []core.WorldPending{{ID: id, TaskHash: hash}},
		Queued:         []string{strings.Repeat("b", 64)},
	}
	st := core.NewState()
	st.World = w
	snap := sealedSnapshotForTest(t, st)
	if err := snap.Validate(); err != nil {
		t.Fatalf("valid world snapshot rejected: %v", err)
	}
	dir := t.TempDir()
	if err := WriteSnapshot(dir, snap); err != nil {
		t.Fatalf("write valid world snapshot: %v", err)
	}
	loaded, err := LoadSnapshot(dir)
	if err != nil {
		t.Fatalf("load valid world snapshot: %v", err)
	}
	if loaded == nil || loaded.State.World == nil {
		t.Fatalf("world snapshot roundtrip lost state: %+v", loaded)
	}
	got := loaded.State.World
	if got.Submitted != w.Submitted || got.Results != w.Results || got.OK != w.OK || got.Failed != w.Failed ||
		got.LastResultCode != w.LastResultCode || len(got.Pending) != 1 || got.Pending[0] != w.Pending[0] ||
		len(got.Queued) != 1 || got.Queued[0] != w.Queued[0] {
		t.Fatalf("world snapshot roundtrip = %+v, want %+v", got, w)
	}
}

func TestSnapshotRejectsInvalidWorldState(t *testing.T) {
	st := core.NewState()
	if err := sealedSnapshotForTest(t, st).Validate(); err != nil {
		t.Fatalf("nil world snapshot rejected: %v", err)
	}
	good := &core.WorldState{Submitted: 1, Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: strings.Repeat("a", 64)}}}
	st.World = good
	if err := sealedSnapshotForTest(t, st).Validate(); err != nil {
		t.Fatalf("valid world snapshot rejected: %v", err)
	}

	invalids := []*core.WorldState{
		{Pending: []core.WorldPending{{ID: "bad", TaskHash: strings.Repeat("a", 64)}}},
		{Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: "short"}}},
		{LastResultCode: "Bad"},
		{Pending: []core.WorldPending{
			{ID: "e-0123456789abcdef", TaskHash: strings.Repeat("a", 64)},
			{ID: "e-0123456789abcdef", TaskHash: strings.Repeat("b", 64)},
		}},
		{Queued: []string{"bad"}},
		{Queued: []string{strings.Repeat("a", 64), strings.Repeat("a", 64)}},
		{Pending: []core.WorldPending{{ID: "e-0123456789abcdef", TaskHash: strings.Repeat("a", 64)}}, Queued: []string{strings.Repeat("a", 64)}},
		{Queued: func() []string {
			q := make([]string, core.WorldQueuedCap+1)
			for i := range q {
				q[i] = strings.Repeat("c", 64-4) + "0000"
			}
			return q
		}()},
		{Pending: func() []core.WorldPending {
			p := make([]core.WorldPending, core.WorldPendingCap+1)
			for i := range p {
				p[i] = core.WorldPending{ID: effectTestID(i), TaskHash: strings.Repeat("a", 64)}
			}
			return p
		}()},
	}
	for i, invalid := range invalids {
		st.World = invalid
		bad := sealedSnapshotForTest(t, st)
		if err := bad.Validate(); !errors.Is(err, ErrSnapshotCorrupt) {
			t.Fatalf("invalid world #%d error = %v, want ErrSnapshotCorrupt", i, err)
		}
		dir := t.TempDir()
		b, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSnapshot(dir); !errors.Is(err, ErrSnapshotCorrupt) {
			t.Fatalf("LoadSnapshot invalid world #%d error = %v, want ErrSnapshotCorrupt", i, err)
		}
	}
}

func effectTestID(i int) string {
	const hexd = "0123456789abcdef"
	b := []byte("e-0000000000000000")
	for k := 0; k < 4 && i > 0; k++ {
		b[len(b)-1-k] = hexd[i%16]
		i /= 16
	}
	return string(b)
}

func TestSnapshotLegacyJSONOmitsWorld(t *testing.T) {
	st := core.NewState()
	snap := sealedSnapshotForTest(t, st)
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"world"`) {
		t.Fatalf("legacy snapshot JSON must omit world: %s", b)
	}
	if err := snap.Validate(); err != nil {
		t.Fatalf("legacy snapshot rejected: %v", err)
	}
}
