package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"buddy/internal/core"
)

const archiveDirName = "archive"

// Archive is one immutable archived log segment. First/Last are the inclusive
// seq range encoded in its file name and verified against its content.
type Archive struct {
	Path  string
	First uint64
	Last  uint64
}

// ArchiveDir returns the archive directory inside the state directory.
func ArchiveDir(stateDir string) string { return filepath.Join(stateDir, archiveDirName) }

// SegmentFileName is the canonical archive file name for the inclusive seq range.
func SegmentFileName(first, last uint64) string {
	return fmt.Sprintf("seg-%d-%d.log", first, last)
}

func eventsFile(stateDir string) string { return filepath.Join(stateDir, "events.log") }

func parseSegmentName(name string) (first, last uint64, ok bool) {
	if !strings.HasPrefix(name, "seg-") || !strings.HasSuffix(name, ".log") {
		return 0, 0, false
	}
	body := strings.TrimSuffix(strings.TrimPrefix(name, "seg-"), ".log")
	parts := strings.Split(body, "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	first, err1 := strconv.ParseUint(parts[0], 10, 64)
	last, err2 := strconv.ParseUint(parts[1], 10, 64)
	if err1 != nil || err2 != nil || first == 0 || last < first {
		return 0, 0, false
	}
	return first, last, true
}

// ListArchives lists archived segments sorted by their first seq. A missing
// archive directory is an empty list.
func ListArchives(stateDir string) ([]Archive, error) {
	entries, err := os.ReadDir(ArchiveDir(stateDir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]Archive, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		first, last, ok := parseSegmentName(e.Name())
		if !ok {
			continue
		}
		out = append(out, Archive{
			Path:  filepath.Join(ArchiveDir(stateDir), e.Name()),
			First: first,
			Last:  last,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].First != out[j].First {
			return out[i].First < out[j].First
		}
		return out[i].Last < out[j].Last
	})
	return out, nil
}

// HasLog reports whether the state directory holds any organism history: a
// non-empty active log, a snapshot, or archived segments.
func HasLog(stateDir string) bool {
	if fi, err := os.Stat(eventsFile(stateDir)); err == nil && fi.Size() > 0 {
		return true
	}
	if fi, err := os.Stat(SnapshotPath(stateDir)); err == nil && fi.Size() > 0 {
		return true
	}
	archives, err := ListArchives(stateDir)
	return err == nil && len(archives) > 0
}

func eventsOf(recs []Sequenced) []core.Event {
	if len(recs) == 0 {
		return nil
	}
	out := make([]core.Event, len(recs))
	for i, r := range recs {
		out[i] = r.Event
	}
	return out
}

// readArchivedRecords verifies and concatenates every archived segment starting
// from base (the genesis root for an unpruned chain, or the snapshot's anchored
// archive base after retention pruning). Archives entirely at or before the
// base are skipped.
func readArchivedRecords(stateDir string, base Base) ([]Sequenced, uint64, string, error) {
	archives, err := ListArchives(stateDir)
	if err != nil {
		return nil, 0, "", err
	}
	var out []Sequenced
	seq, hash := base.Seq, base.Hash
	if seq == 0 {
		hash = genesisPrev
	}
	for _, a := range archives {
		if a.Last <= seq {
			continue // pruned/predating the anchor
		}
		if a.First <= seq {
			return nil, 0, "", fmt.Errorf("archive %s straddles archive base seq %d", a.Path, seq)
		}
		if a.First != seq+1 {
			return nil, 0, "", fmt.Errorf("archive chain gap: %s starts at %d, want %d", a.Path, a.First, seq+1)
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
		out = append(out, r.Records...)
		seq, hash = r.LastSeq, r.LastHash
	}
	return out, seq, hash, nil
}

// ReadAllSequenced verifies and returns every record from the retained archived
// segments and the active log in seq order. Used by read-only views (status/
// narrative/corpse-check/tail) that need the history; boot uses snapshot + tail.
// When retention pruned the genesis-rooted segments, the snapshot's archive base
// anchors the oldest retained segment.
func ReadAllSequenced(stateDir string) ([]Sequenced, error) {
	base := Base{}
	snap, serr := LoadSnapshot(stateDir)
	if serr == nil && snap != nil {
		if verr := verifySnapshotAnchor(stateDir, snap); verr != nil {
			serr = verr
			snap = nil
		}
	}
	if serr != nil {
		if !errors.Is(serr, ErrSnapshotCorrupt) {
			return nil, serr
		}
		// Keep the snapshot corruption as the primary cause when genesis replay
		// cannot run (for example, retention pruned the oldest archives).
		snap = nil
	}
	var snapErr error
	if serr != nil {
		snapErr = serr
	}
	if snap != nil {
		base = Base{Seq: snap.ArchiveBaseSeq, Hash: snap.ArchiveBaseHash}
	}
	archived, seq, hash, err := readArchivedRecords(stateDir, base)
	if err != nil {
		return nil, fallbackError(snapErr, err)
	}
	r, err := ReadFile(eventsFile(stateDir), Base{Seq: seq, Hash: hash})
	if err != nil {
		return nil, fallbackError(snapErr, err)
	}
	out := make([]Sequenced, 0, len(archived)+len(r.Records))
	out = append(out, archived...)
	out = append(out, r.Records...)
	return out, nil
}
