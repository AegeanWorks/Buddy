package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/store"
)

func hashOf(t *testing.T, cfg config.Config) string {
	t.Helper()
	h, err := cfg.Hash()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// Read and write paths both fold snapshot + tail while view commands get the
// full record history from archived segments plus the active log.
func TestCLIRotatedStateReadAndWritePaths(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	hash := hashOf(t, cfg)
	s, _, err := store.Open(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	head := []core.Event{
		core.Genesis{OrganismID: "b-rot", SoftIdentity: "curious", ConfigHash: hash},
		core.Tick{Ts: 1, Dt: 1},
		core.Tick{Ts: 2, Dt: 1},
	}
	if err := s.AppendGroup(head, nil, true); err != nil {
		t.Fatal(err)
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), head)
	arch := core.SegmentArchived{Segment: store.SegmentFileName(1, 4), FirstSeq: 1, LastSeq: 4, Records: 4}
	if err := s.AppendGroup([]core.Event{arch}, nil, true); err != nil {
		t.Fatal(err)
	}
	st, _, _ = core.Reduce(cfg, st, []core.Event{arch})
	snap := store.Snapshot{Version: store.SnapshotVersion, Seq: s.LastSeq(), Hash: s.LastHash(), ConfigHash: hash, State: st}
	if err := s.Rotate(snap, 0); err != nil {
		t.Fatal(err)
	}
	tail := core.Tick{Ts: 3, Dt: 1}
	if err := s.AppendGroup([]core.Event{tail}, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	want, _, _ := core.Reduce(cfg, core.NewState(), append(append(append([]core.Event{}, head...), arch), tail))
	p := &paths{dir: stateDir, world: world}

	_, stRead, recs, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 5 {
		t.Fatalf("readModel history = %d records, want 5", len(recs))
	}
	if !reflect.DeepEqual(stRead, want) {
		t.Fatal("readModel state != full fold")
	}

	lock, err := store.AcquireLock(filepath.Join(stateDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	_, stW, s2, _, err := loadWrite(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if !reflect.DeepEqual(stW, want) {
		t.Fatal("loadWrite state != full fold")
	}
	if s2.LastSeq() != 5 || s2.BaseSeq() != 4 {
		t.Fatalf("loadWrite store base=%d last=%d, want 4/5", s2.BaseSeq(), s2.LastSeq())
	}
}

// A crash after archiving a segment but before its snapshot should be recovered:
// loadWrite folds the post-snapshot archive records into the state, recreates
// the active log at the recovered head, and refreshes the stale snapshot so
// future boots stay fast and future appends continue the chain.
func TestCLILoadWriteRecoversAndRefreshesBehindSnapshot(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	hash := hashOf(t, cfg)
	s, _, err := store.Open(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	head := []core.Event{
		core.Genesis{OrganismID: "b-crash", SoftIdentity: "curious", ConfigHash: hash},
		core.Tick{Ts: 1, Dt: 1},
	}
	if err := s.AppendGroup(head, nil, true); err != nil {
		t.Fatal(err)
	}
	st2, _, _ := core.Reduce(cfg, core.NewState(), head)
	snap := store.Snapshot{Version: store.SnapshotVersion, Seq: s.LastSeq(), Hash: s.LastHash(), ConfigHash: hash, State: st2}
	if err := s.Rotate(snap, 0); err != nil {
		t.Fatal(err)
	}
	tail := []core.Event{core.Tick{Ts: 2, Dt: 1}, core.Tick{Ts: 3, Dt: 1}}
	if err := s.AppendGroup(tail, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Crash between archive rename and snapshot write: archive seg-3-4, no active.
	if err := os.Rename(eventsPath(stateDir), filepath.Join(store.ArchiveDir(stateDir), store.SegmentFileName(3, 4))); err != nil {
		t.Fatal(err)
	}
	want, _, _ := core.Reduce(cfg, st2, tail)

	p := &paths{dir: stateDir, world: world}
	lock, err := store.AcquireLock(filepath.Join(stateDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	_, stW, s2, _, err := loadWrite(p)
	if err != nil {
		lock.Release()
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stW, want) {
		s2.Close()
		lock.Release()
		t.Fatal("recovered state != full fold")
	}
	if s2.BaseSeq() != 4 || s2.LastSeq() != 4 {
		s2.Close()
		lock.Release()
		t.Fatalf("recovered store base=%d last=%d, want 4/4", s2.BaseSeq(), s2.LastSeq())
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	lock.Release()

	got, err := store.LoadSnapshot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Seq != 4 {
		t.Fatalf("stale snapshot was not refreshed: %+v", got)
	}
	if !reflect.DeepEqual(got.State, want) {
		t.Fatal("refreshed snapshot state != recovered state")
	}
	_, stRead, recs, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 4 || !reflect.DeepEqual(stRead, want) {
		t.Fatalf("after recovery readModel: records=%d stateOK=%v", len(recs), reflect.DeepEqual(stRead, want))
	}
}

// init --force on a rotated organism must archive its snapshot + archive dir
// along with the active log, so the fresh organism cannot fold retired history.
func TestInitForceArchivesRotatedState(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	hash := hashOf(t, cfg)
	s, _, err := store.Open(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	head := []core.Event{core.Genesis{OrganismID: "old", SoftIdentity: "curious", ConfigHash: hash}, core.Tick{Ts: 1, Dt: 1}}
	if err := s.AppendGroup(head, nil, true); err != nil {
		t.Fatal(err)
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), head)
	snap := store.Snapshot{Version: store.SnapshotVersion, Seq: s.LastSeq(), Hash: s.LastHash(), ConfigHash: hash, State: st}
	if err := s.Rotate(snap, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", stateDir, "-world", world, "--force"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store.SnapshotPath(stateDir)); !os.IsNotExist(err) {
		t.Fatalf("force init must move the old snapshot aside, stat err=%v", err)
	}
	if matches, _ := filepath.Glob(store.SnapshotPath(stateDir) + ".sealed-*"); len(matches) != 1 {
		t.Fatalf("expected archived snapshot, got %v", matches)
	}
	if matches, _ := filepath.Glob(store.ArchiveDir(stateDir) + ".sealed-*"); len(matches) != 1 {
		t.Fatalf("expected archived segment directory, got %v", matches)
	}
	recs, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Kind != "Genesis" {
		t.Fatalf("fresh organism must be Genesis-only, got %v", recs)
	}
}
