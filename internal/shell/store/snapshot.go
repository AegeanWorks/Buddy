package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"buddy/internal/core"
	"buddy/internal/habitat"
)

// SnapshotVersion is the on-disk snapshot format version.
const SnapshotVersion = 1

// ErrSnapshotCorrupt marks a snapshot file that failed parsing or checksum
// validation. Callers may fall back to full segment replay (or quarantine it).
var ErrSnapshotCorrupt = errors.New("snapshot corrupt")

// ErrSnapshotUnsupported marks a well-formed snapshot from an incompatible
// format version: loaders must refuse it without modifying or quarantining it.
var ErrSnapshotUnsupported = errors.New("snapshot unsupported version")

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
	// ArchiveBaseSeq/Hash anchor the oldest retained archive when retention
	// pruning (archive_keep) removes the genesis-rooted segments. Omitted when
	// the archive chain still starts at seq 1 (omitempty keeps pre-retention
	// snapshots checksum-compatible).
	ArchiveBaseSeq  uint64 `json:"archive_base_seq,omitempty"`
	ArchiveBaseHash string `json:"archive_base_hash,omitempty"`
	Checksum        string `json:"checksum"`
}

type snapshotBody struct {
	Version         int        `json:"version"`
	Seq             uint64     `json:"seq"`
	Hash            string     `json:"hash"`
	ConfigHash      string     `json:"config_hash"`
	State           core.State `json:"state"`
	ArchiveBaseSeq  uint64     `json:"archive_base_seq,omitempty"`
	ArchiveBaseHash string     `json:"archive_base_hash,omitempty"`
}

const snapshotFileName = "snapshot.json"

// SnapshotPath returns the snapshot file path inside the state directory.
func SnapshotPath(stateDir string) string { return filepath.Join(stateDir, snapshotFileName) }

func snapshotChecksum(s Snapshot) (string, error) {
	b, err := json.Marshal(snapshotBody{
		Version:         s.Version,
		Seq:             s.Seq,
		Hash:            s.Hash,
		ConfigHash:      s.ConfigHash,
		State:           s.State,
		ArchiveBaseSeq:  s.ArchiveBaseSeq,
		ArchiveBaseHash: s.ArchiveBaseHash,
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
		return fmt.Errorf("%w: unsupported version %d", ErrSnapshotUnsupported, s.Version)
	}
	if s.Seq == 0 || !validChainHash(s.Hash) || !validChainHash(s.ConfigHash) {
		return fmt.Errorf("%w: incomplete snapshot envelope", ErrSnapshotCorrupt)
	}
	if s.ArchiveBaseSeq > 0 && !validChainHash(s.ArchiveBaseHash) {
		return fmt.Errorf("%w: invalid archive base anchor", ErrSnapshotCorrupt)
	}
	if s.ArchiveBaseSeq > 0 && s.ArchiveBaseSeq >= s.Seq {
		return fmt.Errorf("%w: archive base seq %d must be less than snapshot seq %d", ErrSnapshotCorrupt, s.ArchiveBaseSeq, s.Seq)
	}
	if s.ArchiveBaseSeq == 0 && s.ArchiveBaseHash != "" {
		return fmt.Errorf("%w: archive base hash without seq", ErrSnapshotCorrupt)
	}
	want, err := snapshotChecksum(s)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
	}
	if s.Checksum == "" || s.Checksum != want {
		return fmt.Errorf("%w: checksum mismatch", ErrSnapshotCorrupt)
	}
	if s.State.Habitat != nil && !habitat.Valid(*s.State.Habitat) {
		return fmt.Errorf("%w: invalid habitat state", ErrSnapshotCorrupt)
	}
	if s.State.World != nil && !core.ValidWorld(s.State.World) {
		return fmt.Errorf("%w: invalid world state", ErrSnapshotCorrupt)
	}
	if s.State.Plan != nil && !core.ValidPlan(s.State.Plan) {
		return fmt.Errorf("%w: invalid plan state", ErrSnapshotCorrupt)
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
// error (nil, nil); a malformed/corrupt snapshot wraps ErrSnapshotCorrupt, while
// an unsupported format version wraps ErrSnapshotUnsupported (callers must
// refuse it without modifying or quarantining the file).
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

// archiveBase reads the first record of an archive segment and returns the
// chain position just before it (its seq-1 and Prev hash).
func archiveBase(path string) (Base, error) {
	f, err := os.Open(path)
	if err != nil {
		return Base{}, err
	}
	defer f.Close()
	line, rerr := bufio.NewReader(f).ReadBytes('\n')
	if rerr != nil && rerr != io.EOF {
		return Base{}, rerr
	}
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return Base{}, fmt.Errorf("archive %s is empty", path)
	}
	var first struct {
		Seq  uint64 `json:"seq"`
		Prev string `json:"prev"`
	}
	if err := json.Unmarshal(line, &first); err != nil {
		return Base{}, fmt.Errorf("archive %s first record: %w", path, err)
	}
	if first.Seq < 1 {
		return Base{}, fmt.Errorf("archive %s first record has invalid seq %d", path, first.Seq)
	}
	base := Base{Seq: first.Seq - 1, Hash: first.Prev}
	if base.Seq > 0 && !validChainHash(base.Hash) {
		return Base{}, fmt.Errorf("archive %s first record has invalid prev hash", path)
	}
	if base.Seq == 0 && base.Hash != "" {
		return Base{}, fmt.Errorf("archive %s first record prev should be empty at seq 1", path)
	}
	return base, nil
}

// OldestArchiveBase returns the chain base before the oldest retained archive
// segment (ok=false when no archives exist). Used when refreshing a snapshot
// after crash recovery so retention-pruned archives keep a correct anchor.
func OldestArchiveBase(stateDir string) (Base, bool, error) {
	archives, err := ListArchives(stateDir)
	if err != nil {
		return Base{}, false, err
	}
	if len(archives) == 0 {
		return Base{}, false, nil
	}
	base, err := archiveBase(archives[0].Path)
	if err != nil {
		return Base{}, false, err
	}
	return base, true, nil
}

// Rotate archives the active segment and starts a fresh active log that
// continues from snap. The caller must have appended every final record
// (including SegmentArchived) before calling Rotate.
//
// Order: close old segment -> rename into archive/ -> fsync dirs -> prune old
// archives after snapshot durable (archiveKeep > 0 keeps the newest N) -> write
// snapshot atomically (anchoring the oldest retained archive) -> open new active
// file. A crash between the rename and
// the snapshot leaves the old snapshot plus an archive carrying records beyond
// it; the loader replays those post-snapshot archive records. A crash before
// the new active file is created is recovered by LoadWrite recreating it at the
// snapshot head.
func (s *Store) Rotate(snap Snapshot, archiveKeep int) (err error) {
	closed := false
	rotated := false
	defer func() {
		if closed && !rotated {
			// A failure after closing/renaming leaves the Store half-mutated:
			// poison it so no caller can append to the archived inode.
			s.poisoned = true
		}
	}()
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
	preSum, err := snapshotChecksum(snap)
	if err != nil {
		return err
	}
	snap.Checksum = preSum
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
	if err := s.syncFile(); err != nil {
		return err
	}
	if err := s.file.Close(); err != nil {
		return err
	}
	closed = true
	if err := os.Rename(s.path, dest); err != nil {
		return err
	}
	if err := syncDir(archiveDir); err != nil {
		return err
	}
	if err := syncDir(stateDir); err != nil {
		return err
	}

	archives, err := ListArchives(stateDir)
	if err != nil {
		return err
	}
	// Retain the newest archiveKeep segments; archiveKeep <= 0 keeps all.
	var drop []Archive
	if archiveKeep > 0 && len(archives) > archiveKeep {
		drop = archives[:len(archives)-archiveKeep]
		archives = archives[len(archives)-archiveKeep:]
	}
	if len(archives) > 0 {
		base, berr := archiveBase(archives[0].Path)
		if berr != nil {
			return berr
		}
		snap.ArchiveBaseSeq = base.Seq
		snap.ArchiveBaseHash = base.Hash
	}
	sum, err := snapshotChecksum(snap)
	if err != nil {
		return err
	}
	snap.Checksum = sum
	if err := snap.Validate(); err != nil {
		return err
	}
	if err := WriteSnapshot(stateDir, snap); err != nil {
		return err
	}
	for _, a := range drop {
		// The snapshot is already durable and anchored to the retained set;
		// leftover superseded archives are skipped by readers, so a cleanup
		// failure must not poison a healthy store, but it is surfaced.
		if err := os.Remove(a.Path); err != nil && !os.IsNotExist(err) {
			slog.Warn("archive prune failed; superseded archive will be ignored",
				"path", a.Path, "err", err)
		}
	}
	if len(drop) > 0 {
		if err := syncDir(archiveDir); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	if err := syncDir(stateDir); err != nil {
		_ = f.Close()
		return err
	}
	s.file = f
	s.baseSeq = s.lastSeq
	s.baseHash = s.lastHash
	s.bytes = 0
	s.truncated = 0
	s.poisoned = false
	rotated = true
	return nil
}
