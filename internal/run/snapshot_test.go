package run_test

import (
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

// Rotation at SnapshotRecords archives the segment, writes a snapshot, and
// starts a fresh active log whose chain keeps going: live state == fold(all
// segments) == snapshot + active tail, across multiple rotations.
func TestRunnerRotatesAtSnapshotRecordsAndReplaysEqual(t *testing.T) {
	h := newHarness(t)
	h.cfg.SnapshotRecords = 5
	r := h.runner()

	for i := 0; i < 25; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	stateDir := filepath.Join(h.root, "state")
	archs, err := store.ListArchives(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(archs) < 2 {
		t.Fatalf("expected at least 2 archived segments, got %d", len(archs))
	}
	snap, err := store.LoadSnapshot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if snap == nil {
		t.Fatal("expected a snapshot after rotation")
	}
	if h.sess.St.ArchivedSegments != uint64(len(archs)) {
		t.Fatalf("ArchivedSegments=%d, archives=%d", h.sess.St.ArchivedSegments, len(archs))
	}

	recs, err := store.ReadAllSequenced(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		evs = append(evs, rec.Event)
	}
	full, _, _ := core.Reduce(h.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(full, h.sess.St) {
		t.Fatalf("full-segment fold != live state")
	}

	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot == nil {
		t.Fatal("LoadRead did not use the snapshot")
	}
	fromSnap, _, _ := core.Reduce(h.cfg, loaded.Snapshot.State, loaded.Events)
	if !reflect.DeepEqual(fromSnap, h.sess.St) {
		t.Fatalf("snapshot+tail fold != live state")
	}
}

// With ArchiveKeep configured the runner prunes older archived segments after
// each rotation, while snapshot+tail replay and read-view history stay coherent.
func TestRunnerArchiveKeepPrunesOldSegments(t *testing.T) {
	h := newHarness(t)
	h.cfg.SnapshotRecords = 5
	h.cfg.ArchiveKeep = 1
	r := h.runner()
	for i := 0; i < 25; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	stateDir := filepath.Join(h.root, "state")
	archs, err := store.ListArchives(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(archs) != 1 {
		t.Fatalf("archive_keep=1 should retain 1 segment, got %d", len(archs))
	}
	snap, err := store.LoadSnapshot(stateDir)
	if err != nil || snap == nil {
		t.Fatalf("expected snapshot, err=%v", err)
	}
	if snap.ArchiveBaseSeq != archs[0].First-1 || snap.ArchiveBaseSeq == 0 {
		t.Fatalf("archive anchor seq=%d, want %d (nonzero)", snap.ArchiveBaseSeq, archs[0].First-1)
	}
	if h.sess.St.ArchivedSegments < 2 {
		t.Fatalf("expected >=2 rotations logged, ArchivedSegments=%d", h.sess.St.ArchivedSegments)
	}
	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	folded, _, _ := core.Reduce(h.cfg, loaded.Snapshot.State, loaded.Events)
	if !reflect.DeepEqual(folded, h.sess.St) {
		t.Fatal("snapshot+tail fold after pruned rotations != live state")
	}
	recs, err := store.ReadAllSequenced(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 || recs[0].Seq != archs[0].First {
		t.Fatalf("read history should start at retained archive seq %d, got first=%v", archs[0].First, recs)
	}
}

// When the active segment reaches MaxLogBytes while rotation is enabled, the
// runner archives it instead of halting; the cap only halts with rotation off.
func TestRunnerRotatesBeforeLogCapInsteadOfHalting(t *testing.T) {
	h := newHarness(t)
	h.cfg.MaxLogBytes = 300
	h.cfg.SnapshotRecords = 200000
	r := h.runner()

	for i := 0; i < 15; i++ {
		if err := r.Tick(h.clk.Now()); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
		h.clk.Advance(500 * time.Millisecond)
	}
	if h.sess.St.Mode == core.ModeHalt {
		t.Fatal("cap rotation must not halt the organism")
	}
	stateDir := filepath.Join(h.root, "state")
	snap, err := store.LoadSnapshot(stateDir)
	if err != nil || snap == nil {
		t.Fatalf("expected snapshot from cap rotation, got snap=%v err=%v", snap != nil, err)
	}
	archs, err := store.ListArchives(stateDir)
	if err != nil || len(archs) == 0 {
		t.Fatalf("expected archived segments from cap rotation, got %d (err=%v)", len(archs), err)
	}
}
