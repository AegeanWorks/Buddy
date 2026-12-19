package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"buddy/internal/core"
)

const genesisPrev = ""

type Record struct {
	Seq     uint64          `json:"seq"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
	Prev    string          `json:"prev"`
	Hash    string          `json:"hash"`
}

type Store struct {
	path      string
	file      *os.File
	baseSeq   uint64 // last seq before the active segment (0 for a genesis-rooted log)
	baseHash  string
	lastSeq   uint64
	lastHash  string
	bytes     int64
	truncated int64
	poisoned  bool // a failed/partial write may have left torn bytes
}

// Base is the chain position a log segment continues from. The zero Base is
// the genesis-rooted log (seq 0, no previous hash).
type Base struct {
	Seq  uint64
	Hash string
}

func chainHash(prev string, seq uint64, typ string, payload []byte) string {
	h := sha256.New()
	h.Write([]byte(prev))
	h.Write([]byte{0})
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], seq)
	h.Write(b[:])
	h.Write([]byte(typ))
	h.Write([]byte{0})
	h.Write(payload)
	return hex.EncodeToString(h.Sum(nil))
}

// Open opens the log for appending. Interior corruption is a hard error; a torn
// or corrupt TAIL (the last record incomplete / not chaining) is the one sanctioned
// cut (P8): the tail is truncated to the last valid record and the amount removed
// is reported via TruncatedBytes so boot can log a LogTruncated event.
func Open(path string) (*Store, []core.Event, error) {
	return OpenAt(path, Base{})
}

// OpenAt opens a log segment that continues from base. An empty/missing file
// starts at base; a non-empty file must begin at base.Seq+1 with Prev=base.Hash.
func OpenAt(path string, base Base) (*Store, []core.Event, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(path)
	created := false
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, nil, err
		}
		created = true
		data = nil
	}
	recs, lastSeq, lastHash, torn, err := scanLogFrom(data, base.Seq, base.Hash)
	if err != nil {
		return nil, nil, err
	}
	var newSize int64
	if torn > 0 {
		newSize = int64(len(data)) - torn
		// Truncate by path BEFORE opening the append handle: on Windows an
		// O_APPEND handle lacks FILE_WRITE_DATA, so f.Truncate is denied.
		if err := os.Truncate(path, newSize); err != nil {
			return nil, nil, fmt.Errorf("truncate torn tail: %w", err)
		}
	}
	// A complete final record whose trailing newline was lost is kept (scanLog
	// accepts it); repair the separator so the next append lands on its own line.
	needNewline := torn == 0 && len(data) > 0 && data[len(data)-1] != '\n' && len(recs) > 0
	if needNewline {
		rf, rerr := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o644)
		if rerr != nil {
			return nil, nil, rerr
		}
		if _, werr := rf.WriteString("\n"); werr != nil {
			_ = rf.Close()
			return nil, nil, werr
		}
		if serr := rf.Sync(); serr != nil {
			_ = rf.Close()
			return nil, nil, serr
		}
		if cerr := rf.Close(); cerr != nil {
			return nil, nil, cerr
		}
		newSize = int64(len(data)) + 1
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, nil, err
	}
	if created {
		// Make the new file's directory entry durable (best effort on Windows
		// where directory handles are unsupported; syncDir returns nil there).
		if serr := syncDir(filepath.Dir(path)); serr != nil {
			_ = f.Close()
			return nil, nil, serr
		}
	}
	var size int64
	if torn > 0 {
		size = newSize
		if err := f.Sync(); err != nil {
			f.Close()
			return nil, nil, err
		}
	} else if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	events := make([]core.Event, len(recs))
	for i, r := range recs {
		events[i] = r.Event
	}
	return &Store{path: path, file: f, baseSeq: base.Seq, baseHash: base.Hash, lastSeq: lastSeq, lastHash: lastHash, bytes: size, truncated: torn}, events, nil
}

// Sequenced is one verified log record with its position.
type Sequenced struct {
	Seq   uint64
	Kind  string
	Event core.Event
}

// ReadSequenced re-reads and verifies the log, returning records with their seq.
// It is lenient about a torn tail (returns the valid prefix) and never writes:
// read-only views must not mutate the log.
func ReadSequenced(path string) ([]Sequenced, error) {
	return ReadSequencedAt(path, Base{})
}

// ReadSequencedAt is ReadSequenced for a segment continuing from base.
func ReadSequencedAt(path string, base Base) ([]Sequenced, error) {
	recs, _, _, err := readSequencedAt(path, base)
	return recs, err
}

func readSequencedAt(path string, base Base) ([]Sequenced, uint64, string, error) {
	r, err := ReadFile(path, base)
	if err != nil {
		return nil, 0, "", err
	}
	return r.Records, r.LastSeq, r.LastHash, nil
}

// ReadResult is one verified read of a log file. Exists is false when the file
// is absent (Records is empty and LastSeq/LastHash stay at the base).
type ReadResult struct {
	Records  []Sequenced
	LastSeq  uint64
	LastHash string
	Torn     int64
	Exists   bool
}

// ReadFile reads and verifies one log file continuing from base. It is lenient
// about a torn/corrupt tail (returns the valid prefix, Torn > 0) and never
// writes. The caller treats absence as an empty segment.
func ReadFile(path string, base Base) (ReadResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ReadResult{LastSeq: base.Seq, LastHash: base.Hash}, nil
		}
		return ReadResult{}, err
	}
	recs, lastSeq, lastHash, torn, err := scanLogFrom(data, base.Seq, base.Hash)
	if err != nil {
		return ReadResult{}, err
	}
	return ReadResult{Records: recs, LastSeq: lastSeq, LastHash: lastHash, Torn: torn, Exists: true}, nil
}

// parseRecord validates one log line against the chain (seq continuity, hash,
// prev link) and decodes its event. Returns the verified record and its hash.
func parseRecord(line []byte, lastSeq uint64, lastHash string) (Sequenced, string, error) {
	var r Record
	if err := json.Unmarshal(line, &r); err != nil {
		return Sequenced{}, "", fmt.Errorf("parse record at seq %d: %w", lastSeq+1, err)
	}
	if r.Seq != lastSeq+1 {
		return Sequenced{}, "", fmt.Errorf("seq gap: got %d want %d", r.Seq, lastSeq+1)
	}
	want := chainHash(lastHash, r.Seq, r.Type, r.Payload)
	if want != r.Hash {
		return Sequenced{}, "", fmt.Errorf("hash mismatch at seq %d", r.Seq)
	}
	if r.Prev != lastHash {
		return Sequenced{}, "", fmt.Errorf("prev mismatch at seq %d", r.Seq)
	}
	ev, err := core.Decode(r.Type, r.Payload)
	if err != nil {
		return Sequenced{}, "", err
	}
	return Sequenced{Seq: r.Seq, Kind: r.Type, Event: ev}, r.Hash, nil
}

// scanLog parses and verifies a genesis-rooted log.
func scanLog(data []byte) (recs []Sequenced, lastSeq uint64, lastHash string, tornBytes int64, err error) {
	return scanLogFrom(data, 0, genesisPrev)
}

// scanLogFrom parses and verifies the log bytes continuing from (baseSeq,
// baseHash). Interior corruption (a bad record with more records after it) is a
// hard error. A torn/corrupt TAIL returns the valid prefix plus tornBytes > 0
// with err == nil; the caller decides whether to truncate (Open) or ignore
// (read-only).
//
// A final line without a terminating '\n' is accepted when it is a complete,
// hash-chained record (the separator byte was lost); otherwise it is torn.
func scanLogFrom(data []byte, baseSeq uint64, baseHash string) (recs []Sequenced, lastSeq uint64, lastHash string, tornBytes int64, err error) {
	lastSeq = baseSeq
	lastHash = baseHash
	pos := 0
	for pos < len(data) {
		nl := bytes.IndexByte(data[pos:], '\n')
		var line []byte
		if nl < 0 {
			line = data[pos:]
		} else {
			line = data[pos : pos+nl]
		}
		if len(line) == 0 {
			// Trailing blank lines (one or more) are a torn tail; an interior blank
			// line is corruption.
			if nl >= 0 && len(bytes.TrimSpace(data[pos:])) == 0 {
				return recs, lastSeq, lastHash, int64(len(data) - pos), nil
			}
			return nil, 0, "", 0, fmt.Errorf("empty record line at offset %d", pos)
		}
		if nl < 0 {
			// A final line without '\n' may still be a COMPLETE record whose
			// separator byte was lost (the chain hash does not cover the newline).
			// Accept it when it parses and chains; a complete record of an unknown
			// newer kind is durable data (hard error); anything else is torn.
			if s, hash, perr := parseRecord(line, lastSeq, lastHash); perr == nil {
				recs = append(recs, s)
				lastSeq, lastHash = s.Seq, hash
				return recs, lastSeq, lastHash, 0, nil
			} else {
				var unk *core.UnknownKindError
				if errors.As(perr, &unk) {
					return nil, 0, "", 0, perr
				}
			}
			return recs, lastSeq, lastHash, int64(len(data) - pos), nil
		}
		next := pos + nl + 1
		s, hash, perr := parseRecord(line, lastSeq, lastHash)
		if perr != nil {
			// A well-formed record with an unknown event kind is durable data from a
			// newer version, not a torn write: never silently cut it as a tail.
			var unk *core.UnknownKindError
			if errors.As(perr, &unk) {
				return nil, 0, "", 0, perr
			}
			if len(bytes.TrimSpace(data[next:])) == 0 {
				// failure on the final record (only trailing blank lines after it):
				// a torn or corrupt tail, recoverable by cutting it off
				return recs, lastSeq, lastHash, int64(len(data) - pos), nil
			}
			return nil, 0, "", 0, perr
		}
		recs = append(recs, s)
		lastSeq, lastHash = s.Seq, hash
		pos = next
	}
	return recs, lastSeq, lastHash, 0, nil
}

// AppendGroup appends every record of a group in one Write and advances
// lastSeq/lastHash/bytes only after the write succeeded; fsync=true makes the
// group durable before return. A process crash after the write returns leaves
// the group intact; a power loss mid-write can still persist a valid prefix of
// the group (Open cuts a torn/corrupt tail, and semantic halt prefixes still
// fold to Halt — full group framing is deferred, see LAB Run 24).
func (s *Store) AppendGroup(input, emitted []core.Event, fsync bool) error {
	if s.poisoned {
		return fmt.Errorf("store poisoned: a previous write failed or was partial")
	}
	all := make([]core.Event, 0, len(input)+len(emitted))
	all = append(all, input...)
	all = append(all, emitted...)
	if len(all) == 0 {
		if fsync {
			if err := s.file.Sync(); err != nil {
				s.poisoned = true
				return err
			}
		}
		return nil
	}
	var buf []byte
	seq := s.lastSeq
	lastHash := s.lastHash
	for _, ev := range all {
		typ, payload, err := core.Encode(ev)
		if err != nil {
			return err
		}
		seq++
		h := chainHash(lastHash, seq, typ, payload)
		r := Record{Seq: seq, Type: typ, Payload: payload, Prev: lastHash, Hash: h}
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		buf = append(buf, b...)
		buf = append(buf, '\n')
		lastHash = h
	}
	n, werr := s.file.Write(buf)
	if werr == nil && n != len(buf) {
		werr = io.ErrShortWrite
	}
	if werr != nil {
		// A failed/short write may have left a torn partial record. Best effort:
		// cut back to the last good size so a later append cannot turn the torn
		// tail into interior corruption. The store is poisoned either way: no
		// further appends are allowed from this process.
		if terr := os.Truncate(s.path, s.bytes); terr == nil {
			_, _ = s.file.Seek(s.bytes, io.SeekStart)
		}
		s.poisoned = true
		return werr
	}
	s.bytes += int64(len(buf))
	s.lastSeq = seq
	s.lastHash = lastHash
	if fsync {
		if err := s.file.Sync(); err != nil {
			// The bytes may be on disk but not durable; refuse further appends from
			// this handle so the caller cannot chain from an unconfirmed head.
			s.poisoned = true
			return err
		}
	}
	return nil
}

func (s *Store) Sync() error { return s.file.Sync() }
func (s *Store) Close() error {
	if err := s.file.Sync(); err != nil {
		_ = s.file.Close()
		return err
	}
	return s.file.Close()
}
func (s *Store) LastSeq() uint64  { return s.lastSeq }
func (s *Store) LastHash() string { return s.lastHash }
func (s *Store) Dir() string      { return filepath.Dir(s.path) }
func (s *Store) BaseSeq() uint64  { return s.baseSeq }
func (s *Store) BaseHash() string { return s.baseHash }

// Records is the number of records in the active segment since its base.
func (s *Store) Records() uint64 { return s.lastSeq - s.baseSeq }
func (s *Store) Bytes() int64    { return s.bytes }

// TruncatedBytes reports how many bytes of a torn tail were cut off when this
// store was opened (0 if the log was clean). Boot logs a LogTruncated event.
func (s *Store) TruncatedBytes() int64 { return s.truncated }
