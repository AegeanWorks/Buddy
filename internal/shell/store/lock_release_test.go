package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/shell/store"
)

func TestReleasePreservesForeignLockContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	lock, err := store.AcquireLock(path)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate another owner's lock having replaced this process's lock.
	foreign := "v1:999999999\n"
	if err := os.WriteFile(path, []byte(foreign), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := lock.Release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("foreign lock was removed: %v", err)
	}
	if string(got) != foreign {
		t.Fatalf("foreign lock content changed: %q", got)
	}
	if leftovers, _ := filepath.Glob(path + ".release-*"); len(leftovers) != 0 {
		t.Fatalf("release left trash files: %v", leftovers)
	}
}
