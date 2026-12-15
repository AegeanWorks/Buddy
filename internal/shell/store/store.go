package store

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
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
	path     string
	file     *os.File
	lastSeq  uint64
	lastHash string
	bytes    int64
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

func Open(path string) (*Store, []core.Event, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, nil, err
	}
	events, lastSeq, lastHash, err := readVerify(path)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, nil, err
	}
	var size int64
	if fi, err := f.Stat(); err == nil {
		size = fi.Size()
	}
	return &Store{path: path, file: f, lastSeq: lastSeq, lastHash: lastHash, bytes: size}, events, nil
}

func readVerify(path string) ([]core.Event, uint64, string, error) {
	seqs, lastSeq, lastHash, err := readSequenced(path)
	if err != nil {
		return nil, 0, "", err
	}
	events := make([]core.Event, len(seqs))
	for i, s := range seqs {
		events[i] = s.Event
	}
	return events, lastSeq, lastHash, nil
}

// Sequenced is one verified log record with its position.
type Sequenced struct {
	Seq   uint64
	Kind  string
	Event core.Event
}

// ReadSequenced re-reads and verifies the log, returning records with their seq.
// Narrative and other views use this to cite exact positions.
func ReadSequenced(path string) ([]Sequenced, error) {
	seqs, _, _, err := readSequenced(path)
	return seqs, err
}

func readSequenced(path string) ([]Sequenced, uint64, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, genesisPrev, nil
		}
		return nil, 0, "", err
	}
	var out []Sequenced
	var lastSeq uint64
	lastHash := genesisPrev
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r Record
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, 0, "", fmt.Errorf("parse record at seq %d: %w", lastSeq+1, err)
		}
		if r.Seq != lastSeq+1 {
			return nil, 0, "", fmt.Errorf("seq gap: got %d want %d", r.Seq, lastSeq+1)
		}
		want := chainHash(lastHash, r.Seq, r.Type, r.Payload)
		if want != r.Hash {
			return nil, 0, "", fmt.Errorf("hash mismatch at seq %d", r.Seq)
		}
		if r.Prev != lastHash {
			return nil, 0, "", fmt.Errorf("prev mismatch at seq %d", r.Seq)
		}
		ev, err := core.Decode(r.Type, r.Payload)
		if err != nil {
			return nil, 0, "", err
		}
		out = append(out, Sequenced{Seq: r.Seq, Kind: r.Type, Event: ev})
		lastSeq = r.Seq
		lastHash = r.Hash
	}
	if err := sc.Err(); err != nil {
		return nil, 0, "", err
	}
	return out, lastSeq, lastHash, nil
}

// AppendGroup appends every record of a group in ONE write so a crash mid-group
// cannot leave a half-written group, and advances lastSeq/lastHash/bytes only
// after the write succeeded. fsync=true makes the group durable before return.
func (s *Store) AppendGroup(input, emitted []core.Event, fsync bool) error {
	all := make([]core.Event, 0, len(input)+len(emitted))
	all = append(all, input...)
	all = append(all, emitted...)
	if len(all) == 0 {
		if fsync {
			return s.file.Sync()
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
	if _, err := s.file.Write(buf); err != nil {
		return err
	}
	s.bytes += int64(len(buf))
	s.lastSeq = seq
	s.lastHash = lastHash
	if fsync {
		return s.file.Sync()
	}
	return nil
}

func (s *Store) Sync() error { return s.file.Sync() }
func (s *Store) Close() error {
	_ = s.file.Sync()
	return s.file.Close()
}
func (s *Store) LastSeq() uint64 { return s.lastSeq }
func (s *Store) Bytes() int64    { return s.bytes }
