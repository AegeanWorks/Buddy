package store_test

import (
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/store"
)

func foldLoaded(t *testing.T, cfg config.Config, loaded store.Loaded) core.State {
	t.Helper()
	if loaded.Snapshot != nil {
		st, _, _ := core.Reduce(cfg, loaded.Snapshot.State, loaded.Events)
		return st
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), loaded.Events)
	return st
}

// Chaos: a deterministic random walk of appends, rotations with varying
// archive_keep, torn active tails, clean reopens and read-only loads must
// always recover to the exact folded state and a contiguous retained chain.
func TestChaosRotationTornTailRecovery(t *testing.T) {
	for round := 0; round < 5; round++ {
		rng := rand.New(rand.NewSource(int64(round*97 + 13))) // deterministic PRNG
		stateDir := t.TempDir()
		cfg := config.Default()
		hash := cfgHash(t, cfg)
		st := core.NewState()
		var all []core.Event
		var tick int64

		s, _, err := store.Open(filepath.Join(stateDir, "events.log"))
		if err != nil {
			t.Fatal(err)
		}
		add := func(evs ...core.Event) {
			t.Helper()
			if err := s.AppendGroup(evs, nil, true); err != nil {
				t.Fatalf("round %d append: %v", round, err)
			}
			all = append(all, evs...)
			st, _, _ = core.Reduce(cfg, st, evs)
		}
		add(core.Genesis{OrganismID: "chaos", SoftIdentity: "curious", ConfigHash: hash})
		for i := 0; i < rng.Intn(3)+1; i++ {
			tick++
			add(core.Tick{Ts: tick * 500, Dt: 0})
		}

		for op := 0; op < 20; op++ {
			switch rng.Intn(8) {
			case 0, 1, 2:
				n := rng.Intn(3) + 1
				evs := make([]core.Event, 0, n)
				for j := 0; j < n; j++ {
					tick++
					evs = append(evs, core.Tick{Ts: tick * 500, Dt: 0})
				}
				add(evs...)
			case 3, 4:
				first := s.BaseSeq() + 1
				last := s.LastSeq() + 1
				recs := int(s.Records()) + 1
				add(core.SegmentArchived{Segment: store.SegmentFileName(first, last), FirstSeq: first, LastSeq: last, Records: recs})
				snap := store.Snapshot{Version: store.SnapshotVersion, Seq: s.LastSeq(), Hash: s.LastHash(), ConfigHash: hash, State: st}
				if err := s.Rotate(snap, rng.Intn(3)); err != nil {
					t.Fatalf("round %d op %d rotate: %v", round, op, err)
				}
			case 5:
				// Crash mid-write: append a torn partial record to the active segment.
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				active := filepath.Join(stateDir, "events.log")
				f, err := os.OpenFile(active, os.O_WRONLY|os.O_APPEND, 0o644)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.WriteString(`{"seq":999999,"type":"Tick","payload":`); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				loaded, s2, err := store.LoadWrite(stateDir)
				if err != nil {
					t.Fatalf("round %d op %d torn recovery: %v", round, op, err)
				}
				if s2.TruncatedBytes() == 0 {
					t.Fatalf("round %d op %d: torn tail not truncated", round, op)
				}
				if got := foldLoaded(t, cfg, loaded); !reflect.DeepEqual(got, st) {
					t.Fatalf("round %d op %d: state after torn recovery != folded state", round, op)
				}
				s = s2
			case 6:
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				loaded, s2, err := store.LoadWrite(stateDir)
				if err != nil {
					t.Fatalf("round %d op %d reopen: %v", round, op, err)
				}
				if got := foldLoaded(t, cfg, loaded); !reflect.DeepEqual(got, st) {
					t.Fatalf("round %d op %d: state after reopen != folded state", round, op)
				}
				s = s2
			case 7:
				loaded, err := store.LoadRead(stateDir)
				if err != nil {
					t.Fatalf("round %d op %d LoadRead: %v", round, op, err)
				}
				if got := foldLoaded(t, cfg, loaded); !reflect.DeepEqual(got, st) {
					t.Fatalf("round %d op %d: LoadRead state != folded state", round, op)
				}
			}
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}

		recs, err := store.ReadAllSequenced(stateDir)
		if err != nil {
			t.Fatalf("round %d ReadAllSequenced: %v", round, err)
		}
		if len(recs) == 0 || recs[len(recs)-1].Seq != uint64(len(all)) {
			t.Fatalf("round %d retained chain last seq mismatch: got %v want %d", round, recs, len(all))
		}
		for i := 1; i < len(recs); i++ {
			if recs[i].Seq != recs[i-1].Seq+1 {
				t.Fatalf("round %d retained chain gap at %d: %d -> %d", round, i, recs[i-1].Seq, recs[i].Seq)
			}
		}
		loaded, err := store.LoadRead(stateDir)
		if err != nil {
			t.Fatalf("round %d final LoadRead: %v", round, err)
		}
		if got := foldLoaded(t, cfg, loaded); !reflect.DeepEqual(got, st) {
			t.Fatalf("round %d final state != folded state", round)
		}
	}
}
