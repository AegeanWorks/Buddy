package nooverwrite_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/shell/nooverwrite"
)

func TestMoveNoReplace(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := nooverwrite.Move(src, dst); err != nil {
		t.Fatalf("Move failed: %v", err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source must be removed, stat err=%v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new" {
		t.Fatalf("destination = %q, err=%v", got, err)
	}
}

func TestMoveNoReplaceRefusesExistingTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := nooverwrite.Move(src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected os.ErrExist, got %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "old" {
		t.Fatalf("existing destination changed: %q, err=%v", got, err)
	}
	if got, err := os.ReadFile(src); err != nil || string(got) != "new" {
		t.Fatalf("source must remain on conflict: %q, err=%v", got, err)
	}
}
