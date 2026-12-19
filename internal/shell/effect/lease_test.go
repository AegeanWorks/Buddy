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

func TestClearLeasesMissingDirIsFine(t *testing.T) {
	if err := effect.ClearLeases(t.TempDir()); err != nil {
		t.Fatalf("missing lease dir should be fine, got %v", err)
	}
}
