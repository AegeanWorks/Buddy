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
	if err := s.AppendGroup([]core.Event{core.Tick{Ts: 1, Dt: 1}, core.Tick{Ts: 2, Dt: 1}}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// drop the first line -> seq becomes 2..0 gap
	lines := splitLines(b)
	if len(lines) < 2 {
		t.Fatalf("expected >=2 lines")
	}
	if err := os.WriteFile(path, lines[1], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Open(path); err == nil {
		t.Fatalf("expected corruption error for seq gap")
	}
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
