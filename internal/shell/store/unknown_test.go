package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A well-formed final record with an unknown event kind is durable forward data,
// not a torn write: Open must fail hard and must not truncate it.
func TestUnknownKindFinalRecordIsNotCut(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.log")
	payload := json.RawMessage(`{}`)
	rec := Record{
		Seq:     1,
		Prev:    genesisPrev,
		Type:    "FutureEvent",
		Payload: payload,
	}
	rec.Hash = chainHash(genesisPrev, rec.Seq, rec.Type, rec.Payload)
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	data := append(line, '\n')
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(path); err == nil {
		t.Fatal("unknown final event kind must be a hard error, not a tail cut")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(data) {
		t.Fatalf("unknown kind record was modified/truncated: %q", after)
	}
}

// Even without its trailing newline, a complete hash-valid unknown-kind record
// is durable forward data: Open must fail hard, not cut it as a torn tail.
func TestUnknownKindUnterminatedFinalRecordIsNotCut(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "events.log")
	rec := Record{Seq: 1, Prev: genesisPrev, Type: "FutureEvent", Payload: json.RawMessage(`{}`)}
	rec.Hash = chainHash(genesisPrev, rec.Seq, rec.Type, rec.Payload)
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, line, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(path); err == nil {
		t.Fatal("unterminated unknown final kind must be a hard error")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(line) {
		t.Fatalf("unknown kind record was modified/truncated: %q", after)
	}
}
