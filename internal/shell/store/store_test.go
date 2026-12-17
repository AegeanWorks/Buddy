package store_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/store"
)

func replay(evs []core.Event) core.State {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	return st
}

func TestAppendReplayRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state", "events.log")

	s, evs, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 0 {
		t.Fatalf("expected empty log, got %d", len(evs))
	}
	batch := []core.Event{
		core.Genesis{OrganismID: "buddy-1", SoftIdentity: "curious"},
		core.Tick{Ts: 1, Dt: int64(1e9)},
		core.Perceived{Source: "inbox", Hash: "h1", Size: 10, IsNovel: true},
	}
	if err := s.AppendGroup(batch, []core.Event{core.Briefing{OrganismID: "buddy-1"}}, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s2, evs2, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if len(evs2) != len(batch)+1 {
		t.Fatalf("replayed %d events, want %d", len(evs2), len(batch)+1)
	}
	if got, want := replay(evs2), replay(append(append([]core.Event{}, batch...), core.Briefing{OrganismID: "buddy-1"})); !reflect.DeepEqual(got, want) {
		t.Fatalf("replay state mismatch\n got=%+v\nwant=%+v", got, want)
	}
}

func TestSequenceGapDetected(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.log")
	s, _, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{core.Tick{Ts: 1, Dt: 1}, core.Tick{Ts: 2, Dt: 1}, core.Tick{Ts: 3, Dt: 1}}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// drop the FIRST of three lines: the remaining records start at seq 2, which is
	// an INTERIOR gap (more records follow) -> hard corruption error, not a tail.
	lines := splitLines(b)
	if len(lines) < 3 {
		t.Fatalf("expected >=3 lines")
	}
	if err := os.WriteFile(path, append(lines[1], lines[2]...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Open(path); err == nil {
		t.Fatalf("expected corruption error for interior seq gap")
	}
}

// A torn tail (crash mid-write) is the one sanctioned cut: Open succeeds with the
// valid prefix, reports how many bytes were cut, and truncates the file so the
// chain can continue cleanly.
func TestTornTailTruncatedAndReported(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.log")
	s, _, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "g"},
		core.Tick{Ts: 1, Dt: 1},
		core.Tick{Ts: 2, Dt: 1},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	valid, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// simulate a crash mid-write: a partial record with no terminating newline
	torn := []byte(`{"seq":4,"type":"Tick","payload":{"ts":3`)
	if err := os.WriteFile(path, append(append([]byte{}, valid...), torn...), 0o644); err != nil {
		t.Fatal(err)
	}

	s2, evs, err := store.Open(path)
	if err != nil {
		t.Fatalf("Open should recover a torn tail, got %v", err)
	}
	defer s2.Close()
	if len(evs) != 3 {
		t.Fatalf("expected the 3 valid records, got %d", len(evs))
	}
	if got, want := s2.TruncatedBytes(), int64(len(torn)); got != want {
		t.Fatalf("TruncatedBytes = %d, want %d", got, want)
	}
	// The file must now be exactly the valid prefix, so the next append chains on.
	if err := s2.AppendGroup([]core.Event{core.Tick{Ts: 3, Dt: 1}}, nil, true); err != nil {
		t.Fatal(err)
	}
	s2.Close()
	s3, evs3, err := store.Open(path)
	if err != nil || len(evs3) != 4 {
		if s3 != nil {
			s3.Close()
		}
		t.Fatalf("after truncation+append expected 4 valid events, got %d (err=%v)", len(evs3), err)
	}
	s3.Close()
}

// A corrupt final record (bad hash) is also a recoverable tail cut.
func TestCorruptFinalRecordIsTailCut(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.log")
	s, _, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{core.Tick{Ts: 1, Dt: 1}, core.Tick{Ts: 2, Dt: 1}}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// flip a byte inside the LAST line (payload) so its hash no longer matches
	idx := len(b) - 5
	b[idx] ^= 0x01
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	s2, evs, err := store.Open(path)
	if err != nil {
		t.Fatalf("corrupt LAST record should be cut as tail, got %v", err)
	}
	defer s2.Close()
	if len(evs) != 1 {
		t.Fatalf("expected 1 valid record after tail cut, got %d", len(evs))
	}
	if s2.TruncatedBytes() == 0 {
		t.Fatalf("expected TruncatedBytes > 0")
	}
}

// Interior corruption (a bad record with valid records after it) is a hard error:
// we do NOT silently cut the middle of history.
func TestCorruptInteriorRecordFails(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.log")
	s, _, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{core.Tick{Ts: 1, Dt: 1}, core.Tick{Ts: 2, Dt: 1}, core.Tick{Ts: 3, Dt: 1}}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := splitLines(b)
	if len(lines) < 3 {
		t.Fatalf("expected 3 lines")
	}
	// corrupt a byte in the MIDDLE line
	mid := lines[1]
	mid[len(mid)-4] ^= 0x01
	if err := os.WriteFile(path, append(append(lines[0], mid...), lines[2]...), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Open(path); err == nil {
		t.Fatalf("interior corruption must be a hard error")
	}
}

// Lock: a second AcquireLock fails while held; Release frees it.
func TestLockDoubleAcquireFailsAndReleaseFrees(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	l1, err := store.AcquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcquireLock(path); err == nil {
		t.Fatalf("second acquire must fail while lock is held")
	}
	if err := l1.Release(); err != nil {
		t.Fatal(err)
	}
	l2, err := store.AcquireLock(path)
	if err != nil {
		t.Fatalf("acquire after release should succeed: %v", err)
	}
	_ = l2.Release()
}

func splitLines(b []byte) [][]byte {
	var out [][]byte
	start := 0
	for i := 0; i < len(b); i++ {
		if b[i] == '\n' {
			out = append(out, b[start:i+1])
			start = i + 1
		}
	}
	if start < len(b) {
		out = append(out, b[start:])
	}
	return out
}

// A lock file left by a dead PID must be reclaimed, not brick the state dir.
func TestStaleLockReclaimed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	if err := os.WriteFile(path, []byte("999999"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := store.AcquireLock(path)
	if err != nil {
		t.Fatalf("stale lock should be reclaimed: %v", err)
	}
	defer l.Release()
	if pid := readPID(t, path); pid <= 0 {
		t.Fatalf("lock should record our pid, got %d", pid)
	}
}

func readPID(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, c := range string(b) {
		if c < '0' || c > '9' {
			break
		}
		n = n*10 + int(c-'0')
	}
	return n
}

// Release must not remove a lock that another owner has since replaced.
func TestLockReleaseOwnershipGuarded(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	l, err := store.AcquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("424242"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("release removed a lock owned by another pid: %v", err)
	}
}
