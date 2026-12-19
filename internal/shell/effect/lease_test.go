package effect_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"buddy/internal/shell/effect"
)

func TestLeaseReserveReleaseAndClear(t *testing.T) {
	stateDir := t.TempDir()
	const id1 = "e-0000000000000a01"
	const id2 = "e-0000000000000a02"
	now := time.Unix(1000, 0)

	if effect.LeaseExists(stateDir, id1) {
		t.Fatal("lease should not exist before reserve")
	}
	if err := effect.ReserveLease(stateDir, id1, now, time.Minute); err != nil {
		t.Fatal(err)
	}
	if !effect.LeaseExists(stateDir, id1) {
		t.Fatal("lease should exist after reserve")
	}
	if _, err := os.Stat(filepath.Join(effect.LeaseDir(stateDir), id1+".lease")); err != nil {
		t.Fatalf("lease file missing: %v", err)
	}
	// Double-reserve must be refused (no overlapping execution).
	if err := effect.ReserveLease(stateDir, id1, now, time.Minute); err == nil {
		t.Fatal("duplicate reserve must be rejected")
	}
	if err := effect.ReserveLease(stateDir, id2, now, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := effect.ReleaseLease(stateDir, id1); err != nil {
		t.Fatal(err)
	}
	if effect.LeaseExists(stateDir, id1) {
		t.Fatal("lease should be gone after release")
	}
	// Releasing an absent lease is idempotent; releasing twice is fine.
	if err := effect.ReleaseLease(stateDir, id1); err != nil {
		t.Fatal(err)
	}
	if err := effect.ClearLeases(stateDir); err != nil {
		t.Fatal(err)
	}
	if effect.LeaseExists(stateDir, id2) {
		t.Fatal("ClearLeases should remove all leases")
	}
	if err := effect.ReserveLease(stateDir, "not-an-id", now, time.Minute); err == nil {
		t.Fatal("invalid effect id must be rejected")
	}
	if err := effect.ReleaseLease(stateDir, "not-an-id"); err == nil {
		t.Fatal("invalid effect id must be rejected")
	}
}

func TestLeaseHardLinkNotTrusted(t *testing.T) {
	stateDir := t.TempDir()
	id := "e-0000000000000a03"
	dir := effect.LeaseDir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(dir, id+".lease")); err != nil {
		t.Skip("hard links not permitted on this platform:", err)
	}
	if effect.LeaseExists(stateDir, id) {
		t.Fatal("hard-linked lease must not count as held")
	}
	ids, err := effect.LeaseIDs(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("hard-linked lease must not be listed: %v", ids)
	}
	if err := effect.ReserveLease(stateDir, id, time.Unix(1000, 0), time.Minute); err == nil {
		t.Fatal("reserving over a hard-linked lease must be refused")
	}
}

func TestClearLeasesMissingDirIsFine(t *testing.T) {
	if err := effect.ClearLeases(t.TempDir()); err != nil {
		t.Fatalf("missing lease dir should be fine, got %v", err)
	}
}
