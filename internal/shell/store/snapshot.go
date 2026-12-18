package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"buddy/internal/core"
)

// SnapshotVersion is the on-disk snapshot format version.
const SnapshotVersion = 1

// ErrSnapshotCorrupt marks a snapshot file that failed parsing or checksum
// validation. Callers may fall back to full segment replay (or quarantine it).
var ErrSnapshotCorrupt = errors.New("snapshot corrupt")

// Snapshot is a derived checkpoint of the folded state at Seq with chain head
// Hash and the immutable ConfigHash of the organism. It is a cache over the
// append-only archives, never an authority: a missing/corrupt snapshot falls
// back to replaying every archived segment.
type Snapshot struct {
	Version    int        `json:"version"`
	Seq        uint64     `json:"seq"`
	Hash       string     `json:"hash"`
	ConfigHash string     `json:"config_hash"`
	State      core.State `json:"state"`
	Checksum   string     `json:"checksum"`
}

type snapshotBody struct {
	Version    int        `json:"version"`
	Seq        uint64     `json:"seq"`
	Hash       string     `json:"hash"`
	ConfigHash string     `json:"config_hash"`
	State      core.State `json:"state"`
}

const snapshotFileName = "snapshot.json"

// SnapshotPath returns the snapshot file path inside the state directory.
func SnapshotPath(stateDir string) string { return filepath.Join(stateDir, snapshotFileName) }

func snapshotChecksum(s Snapshot) (string, error) {
	b, err := json.Marshal(snapshotBody{
		Version:    s.Version,
		Seq:        s.Seq,
		Hash:       s.Hash,
		ConfigHash: s.ConfigHash,
		State:      s.State,
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func validChainHash(h string) bool {
	if len(h) != 64 {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

// Validate verifies the snapshot envelope and checksum.
func (s Snapshot) Validate() error {
	if s.Version != SnapshotVersion {
		return fmt.Errorf("%w: unsupported version %d", ErrSnapshotCorrupt, s.Version)
	}
	if s.Seq == 0 || !validChainHash(s.Hash) || !validChainHash(s.ConfigHash) {
		return fmt.Errorf("%w: incomplete snapshot envelope", ErrSnapshotCorrupt)
	}
	want, err := snapshotChecksum(s)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
	}
	if s.Checksum == "" || s.Checksum != want {
		return fmt.Errorf("%w: checksum mismatch", ErrSnapshotCorrupt)
	}
	return nil
}

// WriteSnapshot writes snap atomically (temp file + fsync + rename + dir sync)
// after setting its checksum. A partially written snapshot never replaces the
// previous one.
func WriteSnapshot(stateDir string, snap Snapshot) error {
	if snap.Version == 0 {
		snap.Version = SnapshotVersion
	}
	sum, err := snapshotChecksum(snap)
	if err != nil {
		return err
	}
	snap.Checksum = sum
	if err := snap.Validate(); err != nil {
		return err
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, ".snapshot-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, SnapshotPath(stateDir)); err != nil {
		return err
	}
	cleanup = false
	return syncDir(stateDir)
}

// LoadSnapshot reads and validates the snapshot. A missing snapshot is not an
// error (nil, nil); a malformed/corrupt one wraps ErrSnapshotCorrupt.
func LoadSnapshot(stateDir string) (*Snapshot, error) {
	b, err := os.ReadFile(SnapshotPath(stateDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(b, &snap); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
	}
	if err := snap.Validate(); err != nil {
		return nil, err
	}
	return &snap, nil
}

// quarantineSnapshot moves a corrupt snapshot aside so the next run can start
// from a clean full-replay state without silently deleting the evidence.
func quarantineSnapshot(stateDir string) (string, error) {
	src := SnapshotPath(stateDir)
	dest := src + ".corrupt-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	if err := os.Rename(src, dest); err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	_ = syncDir(stateDir)
	return dest, nil
}

// Rotate archives the active segment and starts a fresh active log that
// continues from snap. The caller must have appended every final record
// (including SegmentArchived) before calling Rotate.
//
// Order: close old segment -> rename into archive/ -> fsync dirs -> write
// snapshot atomically -> open new active file. A crash between the rename and
// the snapshot leaves the old snapshot plus an archive carrying records beyond
// it; the loader replays those post-snapshot archive records. A crash before
// the new active file is created is recovered by LoadWrite recreating it at the
// snapshot head.
func (s *Store) Rotate(snap Snapshot) error {
	if s.poisoned {
		return fmt.Errorf("store poisoned: refusing to rotate")
	}
	if snap.Seq != s.lastSeq || snap.Hash != s.lastHash {
		return fmt.Errorf("snapshot head (%d, %s) does not match active log head (%d, %s)",
			snap.Seq, snap.Hash, s.lastSeq, s.lastHash)
	}
	if snap.Version == 0 {
		snap.Version = SnapshotVersion
	}
	sum, err := snapshotChecksum(snap)
	if err != nil {
		return err
	}
	snap.Checksum = sum
	if err := snap.Validate(); err != nil {
		return err
	}
	first := s.baseSeq + 1
	last := s.lastSeq
	if last < first {
		return fmt.Errorf("active segment is empty; nothing to archive")
	}
	stateDir := filepath.Dir(s.path)
	archiveDir := ArchiveDir(stateDir)
	if err := os.MkdirAll(archiveDir, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(archiveDir, SegmentFileName(first, last))
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("archive segment already exists: %s", dest)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := s.file.Sync(); err != nil {
		return err
	}
	if err := s.file.Close(); err != nil {
		return err
	}
	if err := os.Rename(s.path, dest); err != nil {
		return err
	}
	_ = syncDir(archiveDir)
	_ = syncDir(stateDir)
	if err := WriteSnapshot(stateDir, snap); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	s.file = f
	s.baseSeq = s.lastSeq
	s.baseHash = s.lastHash
	s.bytes = 0
	s.truncated = 0
	s.poisoned = false
	return nil
}
