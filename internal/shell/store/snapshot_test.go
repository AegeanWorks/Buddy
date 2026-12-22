package store_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/store"
)

func cfgHash(t *testing.T, cfg config.Config) string {
	t.Helper()
	h, err := cfg.Hash()
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func appendRecs(t *testing.T, s *store.Store, evs ...core.Event) {
	t.Helper()
	if err := s.AppendGroup(evs, nil, true); err != nil {
		t.Fatal(err)
	}
}

// Build a rotated state dir: archive seg 1..4 (genesis+tick+tick+SegmentArchived),
// snapshot at seq 4, active log holding tail ticks 5..6. Returns cfg + expected state.
func buildRotated(t *testing.T) (string, config.Config, core.State) {
	t.Helper()
	stateDir := t.TempDir()
	cfg := config.Default()
	hash := cfgHash(t, cfg)
	s, _, err := store.Open(filepath.Join(stateDir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	head := []core.Event{
		core.Genesis{OrganismID: "buddy-t", SoftIdentity: "curious", ConfigHash: hash},
		core.Tick{Ts: 1000, Dt: int64(500e6)},
		core.Tick{Ts: 1500, Dt: int64(500e6)},
	}
	appendRecs(t, s, head...)
	st, _, _ := core.Reduce(cfg, core.NewState(), head)
	arch := core.SegmentArchived{Segment: store.SegmentFileName(1, 4), FirstSeq: 1, LastSeq: 4, Records: 4}
	appendRecs(t, s, arch)
	st, _, _ = core.Reduce(cfg, st, []core.Event{arch})
	snap := store.Snapshot{Version: store.SnapshotVersion, Seq: s.LastSeq(), Hash: s.LastHash(), ConfigHash: hash, State: st}
	if err := s.Rotate(snap, 0); err != nil {
		t.Fatal(err)
	}
	tail := []core.Event{
		core.Tick{Ts: 2000, Dt: int64(500e6)},
		core.Tick{Ts: 2500, Dt: int64(500e6)},
	}
	appendRecs(t, s, tail...)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	want, _, _ := core.Reduce(cfg, core.NewState(), append(append(append([]core.Event{}, head...), arch), tail...))
	return stateDir, cfg, want
}

func TestSnapshotRejectsArchiveBaseAtOrPastHead(t *testing.T) {
	stateDir := t.TempDir()
	cfg := config.Default()
	snap := store.Snapshot{
		Version:         store.SnapshotVersion,
		Seq:             4,
		Hash:            strings.Repeat("a", 64),
		ConfigHash:      cfgHash(t, cfg),
		State:           core.NewState(),
		ArchiveBaseSeq:  4,
		ArchiveBaseHash: strings.Repeat("b", 64),
	}
	if err := store.WriteSnapshot(stateDir, snap); !errors.Is(err, store.ErrSnapshotCorrupt) {
		t.Fatalf("archive base at snapshot head must be corrupt, got %v", err)
	}
}

func TestSnapshotRoundTripAndChecksum(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-snap"
	st.TickCount = 7
	st.Energy.Deficit = 0.4
	st.Goals = []core.Goal{{ID: "g-1", Text: "rest well", Provenance: "operator", Mutability: core.GoalMutabilityFixed, Ts: 5}}
	st.Peers = []core.Peer{{ID: "peer-a", Received: 2, Sent: 1, LastSeq: 7}}
	st.SocialReceived = 2
	st.SocialSent = 1
	st.LastPeer = "peer-a"
	st.LastPeerHash = "h-social"
	st.PendingFrom = "peer-a"
	st.PendingNotice = "h-social"
	st.Memories = []core.Memory{{ID: "m-1", Text: "the sky is blue", Provenance: "operator", Ts: 9}}
	snap := store.Snapshot{
		Version:    store.SnapshotVersion,
		Seq:        7,
		Hash:       cfgHash(t, cfg),
		ConfigHash: cfgHash(t, cfg),
		State:      st,
	}
	if err := store.WriteSnapshot(dir, snap); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.Seq != 7 || got.Hash != snap.Hash || got.Checksum == "" {
		t.Fatalf("unexpected snapshot: %+v", got)
	}
	if !reflect.DeepEqual(got.State, st) {
		t.Fatalf("state roundtrip mismatch")
	}
	// Tampering with the state without updating the checksum must be detected.
	got.State.TickCount = 999
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.SnapshotPath(dir), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSnapshot(dir); !errors.Is(err, store.ErrSnapshotCorrupt) {
		t.Fatalf("tampered snapshot: got %v, want ErrSnapshotCorrupt", err)
	}
}

func TestUnsupportedSnapshotVersionRefusedWithoutQuarantine(t *testing.T) {
	stateDir, _, _ := buildRotated(t)
	raw, err := os.ReadFile(store.SnapshotPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m["version"] = store.SnapshotVersion + 1
	next, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.SnapshotPath(stateDir), next, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadSnapshot(stateDir); !errors.Is(err, store.ErrSnapshotUnsupported) {
		t.Fatalf("LoadSnapshot unsupported version err = %v", err)
	}
	if _, err := store.LoadRead(stateDir); !errors.Is(err, store.ErrSnapshotUnsupported) {
		t.Fatalf("LoadRead unsupported version err = %v", err)
	}
	if _, _, err := store.LoadWrite(stateDir); !errors.Is(err, store.ErrSnapshotUnsupported) {
		t.Fatalf("LoadWrite unsupported version err = %v", err)
	}
	if _, err := store.ReadAllSequenced(stateDir); !errors.Is(err, store.ErrSnapshotUnsupported) {
		t.Fatalf("ReadAllSequenced unsupported version err = %v", err)
	}
	after, err := os.ReadFile(store.SnapshotPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, next) {
		t.Fatal("unsupported-version snapshot was modified")
	}
	matches, err := filepath.Glob(store.SnapshotPath(stateDir) + ".corrupt-*")
	if err != nil || len(matches) != 0 {
		t.Fatalf("unsupported-version snapshot must not be quarantined: %v (err=%v)", matches, err)
	}
}

func TestSnapshotArchiveAnchorMismatchIsCorrupt(t *testing.T) {
	stateDir, _, _ := buildRotated(t)
	snap, err := store.LoadSnapshot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	snap.ArchiveBaseSeq = 2
	snap.ArchiveBaseHash = strings.Repeat("a", 64)
	if err := store.WriteSnapshot(stateDir, *snap); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot != nil {
		t.Fatal("mismatched archive anchor must not be trusted as a snapshot")
	}
	if len(loaded.Events) != 6 {
		t.Fatalf("expected full-replay fallback, got %d events", len(loaded.Events))
	}
}

func TestSnapshotAnchorToleratesSupersededOldArchive(t *testing.T) {
	stateDir, cfg, _ := buildRotated(t)
	archives, err := store.ListArchives(stateDir)
	if err != nil || len(archives) != 1 {
		t.Fatalf("buildRotated archives: %+v err=%v", archives, err)
	}
	oldPath := archives[0].Path
	oldBytes, err := os.ReadFile(oldPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded, s, err := store.LoadWrite(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	tick := core.Tick{Ts: 3000, Dt: int64(500e6)}
	appendRecs(t, s, tick)
	st, _, _ := core.Reduce(cfg, loaded.Snapshot.State, append(append([]core.Event{}, loaded.Events...), tick))
	snap := store.Snapshot{
		Version:    store.SnapshotVersion,
		Seq:        s.LastSeq(),
		Hash:       s.LastHash(),
		ConfigHash: cfgHash(t, cfg),
		State:      st,
	}
	if err := s.Rotate(snap, 1); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash between snapshot write and pruning the superseded archive.
	if err := os.WriteFile(oldPath, oldBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Snapshot == nil || got.Snapshot.ArchiveBaseSeq != 4 {
		t.Fatalf("expected anchored snapshot tolerated with extra old archive, got %+v", got.Snapshot)
	}
}

func TestRotateSnapshotLoadAndAppend(t *testing.T) {
	stateDir, cfg, want := buildRotated(t)
	archs, err := store.ListArchives(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(archs) != 1 || archs[0].First != 1 || archs[0].Last != 4 {
		t.Fatalf("unexpected archives: %+v", archs)
	}

	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot == nil || loaded.Snapshot.Seq != 4 || loaded.LastSeq != 6 || loaded.ActiveRecords != 2 {
		t.Fatalf("unexpected LoadRead: %+v", loaded)
	}
	if len(loaded.Events) != 2 {
		t.Fatalf("expected 2 tail events, got %d", len(loaded.Events))
	}
	got, _, _ := core.Reduce(cfg, loaded.Snapshot.State, loaded.Events)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("snapshot+tail fold != full fold")
	}

	recs, err := store.ReadAllSequenced(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 6 {
		t.Fatalf("expected 6 total records, got %d", len(recs))
	}
	for i, r := range recs {
		if r.Seq != uint64(i+1) {
			t.Fatalf("record %d seq=%d, want %d", i, r.Seq, i+1)
		}
	}
	if recs[0].Kind != "Genesis" || recs[len(recs)-1].Kind != "Tick" {
		t.Fatalf("unexpected record kinds: first=%s last=%s", recs[0].Kind, recs[len(recs)-1].Kind)
	}

	loaded2, s, err := store.LoadWrite(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded2.Snapshot == nil || s.LastSeq() != 6 || s.BaseSeq() != 4 || len(loaded2.Events) != 2 {
		t.Fatalf("unexpected LoadWrite: loaded=%+v base=%d last=%d", loaded2, s.BaseSeq(), s.LastSeq())
	}
	appendRecs(t, s, core.Tick{Ts: 3000, Dt: int64(500e6)})
	last := s.LastSeq()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if last != 7 {
		t.Fatalf("next append seq = %d, want 7", last)
	}
	recs, err = store.ReadAllSequenced(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 7 {
		t.Fatalf("expected 7 records after append, got %d", len(recs))
	}
}

func TestCorruptSnapshotFallsBackToFullReplay(t *testing.T) {
	stateDir, cfg, want := buildRotated(t)
	if _, err := os.Stat(store.SnapshotPath(stateDir)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.SnapshotPath(stateDir), []byte(`{"version":1,"seq":4`), 0o644); err != nil {
		t.Fatal(err)
	}

	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot != nil {
		t.Fatalf("corrupt snapshot must fall back to full replay, got snapshot")
	}
	if len(loaded.Events) != 6 || loaded.LastSeq != 6 {
		t.Fatalf("fallback should replay all 6 records, got %d last=%d", len(loaded.Events), loaded.LastSeq)
	}
	got, _, _ := core.Reduce(cfg, core.NewState(), loaded.Events)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("full-replay fallback state mismatch")
	}

	loadedW, s, err := store.LoadWrite(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loadedW.Snapshot != nil || len(loadedW.Events) != 6 {
		t.Fatalf("LoadWrite fallback unexpected: snap=%v events=%d", loadedW.Snapshot != nil, len(loadedW.Events))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	matches, err := filepath.Glob(store.SnapshotPath(stateDir) + ".corrupt-*")
	if err != nil || len(matches) != 1 {
		t.Fatalf("corrupt snapshot must be quarantined, got %v (err=%v)", matches, err)
	}
}

func TestLoadRecoversCrashAfterArchiveRenameBeforeSnapshot(t *testing.T) {
	stateDir, cfg, want := buildRotated(t)
	// Simulate a second rotation crashing after the rename to archive and before
	// the snapshot is written: archive the active tail (seq 5..6) as seg-5-6.log
	// while the snapshot still points at seq 4 and events.log is gone.
	active := filepath.Join(stateDir, "events.log")
	dest := filepath.Join(store.ArchiveDir(stateDir), store.SegmentFileName(5, 6))
	if err := os.Rename(active, dest); err != nil {
		t.Fatal(err)
	}

	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot == nil || loaded.Snapshot.Seq != 4 || len(loaded.Events) != 2 || loaded.LastSeq != 6 || loaded.ActiveRecords != 0 {
		t.Fatalf("unexpected recovery load: snapshot=%+v events=%d last=%d active=%d",
			loaded.Snapshot, len(loaded.Events), loaded.LastSeq, loaded.ActiveRecords)
	}
	got, _, _ := core.Reduce(cfg, loaded.Snapshot.State, loaded.Events)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("recovered snapshot+archive-tail state != full fold")
	}

	loadedW, s, err := store.LoadWrite(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loadedW.ActiveRecords != 0 || loadedW.LastSeq != 6 || s.BaseSeq() != 6 || s.LastSeq() != 6 {
		t.Fatalf("LoadWrite recovery: loaded=%+v base=%d last=%d", loadedW, s.BaseSeq(), s.LastSeq())
	}
	appendRecs(t, s, core.Tick{Ts: 4000, Dt: int64(500e6)})
	if s.LastSeq() != 7 {
		t.Fatalf("post-recovery append seq = %d, want 7", s.LastSeq())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	recs, err := store.ReadAllSequenced(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 7 {
		t.Fatalf("expected 7 records after recovery append, got %d", len(recs))
	}
}

func TestLoadRecoversCrashAfterSnapshotBeforeNewActive(t *testing.T) {
	// Simulate a crash after WriteSnapshot and before opening the new active log:
	// snapshot at seq 4, archive seg-1-4, and no events.log.
	dir := t.TempDir()
	cfg := config.Default()
	hash := cfgHash(t, cfg)
	stOpen, _, err := store.Open(filepath.Join(dir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	head := []core.Event{
		core.Genesis{OrganismID: "buddy-c", SoftIdentity: "curious", ConfigHash: hash},
		core.Tick{Ts: 1, Dt: 1},
		core.Tick{Ts: 2, Dt: 1},
	}
	appendRecs(t, stOpen, head...)
	st, _, _ := core.Reduce(cfg, core.NewState(), head)
	arch := core.SegmentArchived{Segment: store.SegmentFileName(1, 4), FirstSeq: 1, LastSeq: 4, Records: 4}
	appendRecs(t, stOpen, arch)
	st, _, _ = core.Reduce(cfg, st, []core.Event{arch})
	snap := store.Snapshot{Version: store.SnapshotVersion, Seq: stOpen.LastSeq(), Hash: stOpen.LastHash(), ConfigHash: hash, State: st}
	if err := stOpen.Rotate(snap, 0); err != nil {
		t.Fatal(err)
	}
	if err := stOpen.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "events.log")); err != nil {
		t.Fatal(err)
	}
	loaded, s, err := store.LoadWrite(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot == nil || loaded.Snapshot.Seq != 4 || loaded.LastSeq != 4 || s.BaseSeq() != 4 || s.LastSeq() != 4 {
		t.Fatalf("missing active after snapshot: loaded=%+v base=%d last=%d", loaded, s.BaseSeq(), s.LastSeq())
	}
	appendRecs(t, s, core.Tick{Ts: 3, Dt: 1})
	if s.LastSeq() != 5 {
		t.Fatalf("append after missing-active recovery seq=%d want 5", s.LastSeq())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// Retention pruning: Rotate(archiveKeep=2) keeps the newest two segments and
// anchors the oldest retained segment's base in the snapshot, so boot
// (snapshot+tail) and read views (ReadAllSequenced from the anchor) stay valid.
func TestArchiveRetentionPrunesOldestAndAnchorsBase(t *testing.T) {
	stateDir := t.TempDir()
	cfg := config.Default()
	hash := cfgHash(t, cfg)
	s, _, err := store.Open(filepath.Join(stateDir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	var all []core.Event
	st := core.NewState()
	add := func(ev ...core.Event) {
		if err := s.AppendGroup(ev, nil, true); err != nil {
			t.Fatal(err)
		}
		all = append(all, ev...)
		st, _, _ = core.Reduce(cfg, st, ev)
	}
	add(core.Genesis{OrganismID: "retain", SoftIdentity: "curious", ConfigHash: hash},
		core.Tick{Ts: 1, Dt: int64(500e6)}, core.Tick{Ts: 2, Dt: int64(500e6)})
	for rot := 1; rot <= 3; rot++ {
		if rot > 1 {
			add(core.Tick{Ts: int64(100 * rot), Dt: int64(500e6)}, core.Tick{Ts: int64(100*rot + 1), Dt: int64(500e6)})
		}
		first := s.BaseSeq() + 1
		last := s.LastSeq() + 1
		recs := int(s.Records()) + 1
		add(core.SegmentArchived{Segment: store.SegmentFileName(first, last), FirstSeq: first, LastSeq: last, Records: recs})
		snap := store.Snapshot{Version: store.SnapshotVersion, Seq: s.LastSeq(), Hash: s.LastHash(), ConfigHash: hash, State: st}
		if err := s.Rotate(snap, 2); err != nil {
			t.Fatalf("rotation %d: %v", rot, err)
		}
	}
	// Tail record in the active segment after the last rotation.
	add(core.Tick{Ts: 999, Dt: int64(500e6)})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	archs, err := store.ListArchives(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(archs) != 2 {
		t.Fatalf("archive_keep=2 should retain 2 segments, got %d (%+v)", len(archs), archs)
	}
	if archs[0].First != 5 {
		t.Fatalf("oldest retained archive should start at seq 5, got %d", archs[0].First)
	}
	if _, err := os.Stat(filepath.Join(store.ArchiveDir(stateDir), store.SegmentFileName(1, 4))); !os.IsNotExist(err) {
		t.Fatalf("oldest archive seg-1-4 should be pruned, stat err=%v", err)
	}
	snap, err := store.LoadSnapshot(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if snap == nil || snap.ArchiveBaseSeq != 4 || snap.ArchiveBaseHash == "" {
		t.Fatalf("snapshot archive anchor = %+v", snap)
	}

	// Read views start at the retained anchor and verify the chain.
	recs, err := store.ReadAllSequenced(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != len(all)-4 || recs[0].Seq != 5 || recs[len(recs)-1].Seq != uint64(len(all)) {
		t.Fatalf("ReadAllSequenced: len=%d first=%d last=%d, want len=%d first=5 last=%d",
			len(recs), recs[0].Seq, recs[len(recs)-1].Seq, len(all)-4, len(all))
	}
	for i, r := range recs {
		if r.Seq != uint64(5+i) {
			t.Fatalf("retained chain gap at index %d: seq=%d want %d", i, r.Seq, 5+i)
		}
	}

	// Boot uses snapshot + active tail and reproduces the full folded state.
	loaded, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Snapshot == nil || loaded.LastSeq != uint64(len(all)) {
		t.Fatalf("LoadRead after pruning: snap=%v last=%d want last=%d", loaded.Snapshot != nil, loaded.LastSeq, len(all))
	}
	folded, _, _ := core.Reduce(cfg, loaded.Snapshot.State, loaded.Events)
	if !reflect.DeepEqual(folded, st) {
		t.Fatal("snapshot+tail fold after pruning != full folded state")
	}

	// With the genesis-rooted archives pruned, a corrupt snapshot cannot full-
	// replay from genesis: the loader fails closed instead of guessing.
	if err := os.WriteFile(store.SnapshotPath(stateDir), []byte(`{"bad":true`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadRead(stateDir); err == nil {
		t.Fatal("corrupt snapshot with pruned archives must not full-replay silently")
	} else if !errors.Is(err, store.ErrSnapshotCorrupt) || !strings.Contains(err.Error(), "fallback replay failed") {
		t.Fatalf("LoadRead error lost snapshot cause: %v", err)
	}
	if _, _, err := store.LoadWrite(stateDir); err == nil {
		t.Fatal("corrupt snapshot with pruned archives must fail on write load")
	} else if !errors.Is(err, store.ErrSnapshotCorrupt) || !strings.Contains(err.Error(), "fallback replay failed") {
		t.Fatalf("LoadWrite error lost snapshot cause: %v", err)
	}
	if _, err := store.ReadAllSequenced(stateDir); err == nil {
		t.Fatal("corrupt snapshot with pruned archives must fail ReadAllSequenced")
	} else if !errors.Is(err, store.ErrSnapshotCorrupt) || !strings.Contains(err.Error(), "fallback replay failed") {
		t.Fatalf("ReadAllSequenced error lost snapshot cause: %v", err)
	}
	if _, err := os.Stat(store.SnapshotPath(stateDir)); err != nil {
		t.Fatalf("unrecoverable fallback quarantined the snapshot anchor: %v", err)
	}
}

func TestTornTailWithSnapshotTruncatesOnWriteOnly(t *testing.T) {
	stateDir, cfg, _ := buildRotated(t)
	// Append one valid record then a torn partial line to the active segment.
	loaded, s, err := store.LoadWrite(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	appendRecs(t, s, core.Tick{Ts: 9000, Dt: int64(500e6)})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	_ = loaded
	active := filepath.Join(stateDir, "events.log")
	raw, err := os.ReadFile(active)
	if err != nil {
		t.Fatal(err)
	}
	torn := []byte(`{"seq":99,"type":"Tick","payload":{"ts":1`)
	if err := os.WriteFile(active, append(raw, torn...), 0o644); err != nil {
		t.Fatal(err)
	}

	read, err := store.LoadRead(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if read.Snapshot == nil || read.LastSeq != 7 || read.ActiveRecords != 3 {
		t.Fatalf("read must ignore torn tail without truncating: snap=%v last=%d active=%d",
			read.Snapshot != nil, read.LastSeq, read.ActiveRecords)
	}
	if rawAfter, _ := os.ReadFile(active); len(rawAfter) != len(raw)+len(torn) {
		t.Fatalf("LoadRead must not mutate the log")
	}

	loadedW, sw, err := store.LoadWrite(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if loadedW.LastSeq != 7 || sw.TruncatedBytes() != int64(len(torn)) {
		t.Fatalf("write load: last=%d truncated=%d want last=7 truncated=%d",
			loadedW.LastSeq, sw.TruncatedBytes(), len(torn))
	}
	if err := sw.Close(); err != nil {
		t.Fatal(err)
	}
	_ = cfg
}
