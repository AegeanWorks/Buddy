package store

import (
	"errors"
	"fmt"

	"buddy/internal/core"
)

// Loaded is the verified boot state of a state directory. Snapshot != nil means
// Events are the tail after Snapshot.State (post-snapshot archive records plus
// the active segment, in seq order). Snapshot == nil means Events are the full
// log from genesis and the caller folds them into a NewState.
type Loaded struct {
	Snapshot      *Snapshot
	Events        []core.Event
	LastSeq       uint64
	LastHash      string
	ActiveRecords int
}

// readArchiveTail folds the chain forward from the snapshot head, returning
// every archived record with seq > snapSeq. Archives at or before the snapshot
// are skipped by their encoded range.
func readArchiveTail(stateDir string, snapSeq uint64, snapHash string) ([]core.Event, uint64, string, error) {
	archives, err := ListArchives(stateDir)
	if err != nil {
		return nil, 0, "", err
	}
	seq, hash := snapSeq, snapHash
	var evs []core.Event
	for _, a := range archives {
		if a.Last <= snapSeq {
			continue
		}
		if a.First <= seq {
			return nil, 0, "", fmt.Errorf("archive %s straddles snapshot seq %d", a.Path, snapSeq)
		}
		if a.First != seq+1 {
			return nil, 0, "", fmt.Errorf("archive chain gap after snapshot: %s starts at %d, want %d", a.Path, a.First, seq+1)
		}
		r, err := ReadFile(a.Path, Base{Seq: seq, Hash: hash})
		if err != nil {
			return nil, 0, "", err
		}
		if !r.Exists || len(r.Records) == 0 {
			return nil, 0, "", fmt.Errorf("archive %s is empty", a.Path)
		}
		if r.Torn > 0 || r.Records[0].Seq != a.First || r.LastSeq != a.Last {
			return nil, 0, "", fmt.Errorf("archive %s content range %d-%d does not match name %d-%d (torn=%d)",
				a.Path, r.Records[0].Seq, r.LastSeq, a.First, a.Last, r.Torn)
		}
		evs = append(evs, eventsOf(r.Records)...)
		seq, hash = r.LastSeq, r.LastHash
	}
	return evs, seq, hash, nil
}

// verifySnapshotAnchor cross-checks the snapshot's retention anchor against the
// oldest retained archive, so a checksum-valid snapshot with a wrong prefix
// anchor is treated as corrupt instead of silently mis-anchoring reads.
func verifySnapshotAnchor(stateDir string, snap *Snapshot) error {
	archives, err := ListArchives(stateDir)
	if err != nil {
		return err
	}
	if len(archives) == 0 {
		if snap.ArchiveBaseSeq != 0 || snap.ArchiveBaseHash != "" {
			return fmt.Errorf("%w: archive base anchor without archives", ErrSnapshotCorrupt)
		}
		return nil
	}
	if snap.ArchiveBaseSeq == 0 && snap.ArchiveBaseHash == "" {
		base, err := archiveBase(archives[0].Path)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
		}
		if base.Seq == 0 && base.Hash == "" {
			return nil
		}
		return fmt.Errorf("%w: archive anchor (0,) mismatches oldest archive base (%d,%s)",
			ErrSnapshotCorrupt, base.Seq, base.Hash)
	}
	// Retention may have crashed after writing the new snapshot but before
	// removing superseded archives. Accept the snapshot anchor if it matches any
	// retained archive's base (normally the oldest; older extras are skipped by
	// the retention-aware readers).
	for _, a := range archives {
		base, err := archiveBase(a.Path)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrSnapshotCorrupt, err)
		}
		if snap.ArchiveBaseSeq == base.Seq && snap.ArchiveBaseHash == base.Hash {
			return nil
		}
	}
	return fmt.Errorf("%w: archive anchor (%d,%s) matches no retained archive base",
		ErrSnapshotCorrupt, snap.ArchiveBaseSeq, snap.ArchiveBaseHash)
}

func fallbackError(snapErr, fallbackErr error) error {
	if snapErr == nil {
		return fallbackErr
	}
	return fmt.Errorf("snapshot unusable (%w); fallback replay failed: %v", snapErr, fallbackErr)
}

// LoadRead loads the folded state basis for read-only commands. It never writes
// (a torn active tail is ignored by the lenient read, not truncated). A missing
// or corrupt snapshot falls back to full replay from the archived segments.
func LoadRead(stateDir string) (Loaded, error) {
	snap, err := LoadSnapshot(stateDir)
	if err == nil && snap != nil {
		if verr := verifySnapshotAnchor(stateDir, snap); verr != nil {
			err = verr
			snap = nil
		}
	}
	var snapErr error
	if err != nil {
		if !errors.Is(err, ErrSnapshotCorrupt) {
			return Loaded{}, err
		}
		snapErr = err
		snap = nil
	}
	if snap != nil {
		evs, seq, hash, err := readArchiveTail(stateDir, snap.Seq, snap.Hash)
		if err != nil {
			return Loaded{}, err
		}
		r, err := ReadFile(eventsFile(stateDir), Base{Seq: seq, Hash: hash})
		if err != nil {
			return Loaded{}, err
		}
		evs = append(evs, eventsOf(r.Records)...)
		return Loaded{
			Snapshot:      snap,
			Events:        evs,
			LastSeq:       r.LastSeq,
			LastHash:      r.LastHash,
			ActiveRecords: len(r.Records),
		}, nil
	}
	archived, seq, hash, err := readArchivedRecords(stateDir, Base{})
	if err != nil {
		return Loaded{}, fallbackError(snapErr, err)
	}
	r, err := ReadFile(eventsFile(stateDir), Base{Seq: seq, Hash: hash})
	if err != nil {
		return Loaded{}, fallbackError(snapErr, err)
	}
	all := make([]core.Event, 0, len(archived)+len(r.Records))
	all = append(all, eventsOf(archived)...)
	all = append(all, eventsOf(r.Records)...)
	return Loaded{
		Events:        all,
		LastSeq:       r.LastSeq,
		LastHash:      r.LastHash,
		ActiveRecords: len(r.Records),
	}, nil
}

// LoadWrite opens the active log for writing and returns the state basis to
// fold. A torn active tail is truncated and reported via the Store's
// TruncatedBytes so boot can log LogTruncated. A corrupt snapshot is moved to a
// .corrupt-* sibling and the caller falls back to full replay.
func LoadWrite(stateDir string) (Loaded, *Store, error) {
	snap, err := LoadSnapshot(stateDir)
	if err == nil && snap != nil {
		if verr := verifySnapshotAnchor(stateDir, snap); verr != nil {
			err = verr
			snap = nil
		}
	}
	var snapErr error
	if err != nil {
		if !errors.Is(err, ErrSnapshotCorrupt) {
			return Loaded{}, nil, err
		}
		snapErr = err
		snap = nil
	}
	if snap != nil {
		evs, seq, hash, err := readArchiveTail(stateDir, snap.Seq, snap.Hash)
		if err != nil {
			return Loaded{}, nil, err
		}
		s, active, err := OpenAt(eventsFile(stateDir), Base{Seq: seq, Hash: hash})
		if err != nil {
			return Loaded{}, nil, err
		}
		evs = append(evs, active...)
		return Loaded{
			Snapshot:      snap,
			Events:        evs,
			LastSeq:       s.LastSeq(),
			LastHash:      s.LastHash(),
			ActiveRecords: len(active),
		}, s, nil
	}
	archived, seq, hash, err := readArchivedRecords(stateDir, Base{})
	if err != nil {
		return Loaded{}, nil, fallbackError(snapErr, err)
	}
	s, active, err := OpenAt(eventsFile(stateDir), Base{Seq: seq, Hash: hash})
	if err != nil {
		return Loaded{}, nil, fallbackError(snapErr, err)
	}
	if snapErr != nil {
		_, _ = quarantineSnapshot(stateDir)
	}
	all := make([]core.Event, 0, len(archived)+len(active))
	all = append(all, eventsOf(archived)...)
	all = append(all, active...)
	return Loaded{
		Events:        all,
		LastSeq:       s.LastSeq(),
		LastHash:      s.LastHash(),
		ActiveRecords: len(active),
	}, s, nil
}
