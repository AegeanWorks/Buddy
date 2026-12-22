package store

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/habitat"
)

func sealedSnapshotForTest(t *testing.T, st core.State) Snapshot {
	t.Helper()
	snap := Snapshot{
		Version:    SnapshotVersion,
		Seq:        2,
		Hash:       strings.Repeat("a", 64),
		ConfigHash: strings.Repeat("b", 64),
		State:      st,
	}
	sum, err := snapshotChecksum(snap)
	if err != nil {
		t.Fatal(err)
	}
	snap.Checksum = sum
	return snap
}

func TestSnapshotRejectsInvalidHabitatState(t *testing.T) {
	valid := habitat.New()
	st := core.NewState()
	st.Habitat = &valid
	good := sealedSnapshotForTest(t, st)
	if err := good.Validate(); err != nil {
		t.Fatalf("valid habitat snapshot rejected: %v", err)
	}
	zero := habitat.State{}
	st.Habitat = &zero
	if err := sealedSnapshotForTest(t, st).Validate(); err != nil {
		t.Fatalf("zero-value habitat snapshot rejected: %v", err)
	}
	st.Habitat = nil
	if err := sealedSnapshotForTest(t, st).Validate(); err != nil {
		t.Fatalf("nil habitat snapshot rejected: %v", err)
	}

	invalids := []habitat.State{
		{Place: habitat.PlaceDen, Carrying: habitat.CarryCap + 1},
		{Place: habitat.Place(7), GroveYield: 1},
		{Place: habitat.PlaceDen, Hunger: -0.1, GroveYield: 1},
		{Place: habitat.PlaceDen, GroveYield: habitat.GroveCap + 1},
		{Place: habitat.PlaceDen, RegrowS: habitat.GroveRegrowS},
		{Place: habitat.PlaceDen, Hunger: math.Copysign(0, -1)},
		{Place: habitat.PlaceDen, GroveYield: habitat.GroveCap, RegrowS: 1},
	}
	for _, invalid := range invalids {
		st.Habitat = &invalid
		bad := sealedSnapshotForTest(t, st)
		if err := bad.Validate(); !errors.Is(err, ErrSnapshotCorrupt) {
			t.Fatalf("invalid habitat %+v error = %v, want ErrSnapshotCorrupt", invalid, err)
		}
		dir := t.TempDir()
		b, err := json.Marshal(bad)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "snapshot.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadSnapshot(dir); !errors.Is(err, ErrSnapshotCorrupt) {
			t.Fatalf("LoadSnapshot invalid habitat %+v error = %v, want ErrSnapshotCorrupt", invalid, err)
		}
	}
}

func TestSnapshotRoundTripsValidHabitat(t *testing.T) {
	h := habitat.State{
		Place:      habitat.PlaceGrove,
		Hunger:     0.4,
		Carrying:   1,
		GroveYield: 1,
		RegrowS:    12.5,
		Moves:      2,
		Forages:    1,
		Eats:       1,
	}
	st := core.NewState()
	st.Habitat = &h
	snap := sealedSnapshotForTest(t, st)
	dir := t.TempDir()
	if err := WriteSnapshot(dir, snap); err != nil {
		t.Fatalf("write valid habitat snapshot: %v", err)
	}
	loaded, err := LoadSnapshot(dir)
	if err != nil {
		t.Fatalf("load valid habitat snapshot: %v", err)
	}
	if loaded == nil || loaded.State.Habitat == nil || *loaded.State.Habitat != h {
		t.Fatalf("habitat snapshot roundtrip = %+v, want %+v", loaded, h)
	}
}
