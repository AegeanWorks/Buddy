package nooverwrite

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenameNoReplaceFallback(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(src, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := renameNoReplace(src, dst)
	if err != nil && strings.Contains(err.Error(), "unsupported") {
		t.Skipf("no-replace rename fallback unsupported: %v", err)
	}
	if !errors.Is(err, os.ErrExist) && !os.IsExist(err) {
		t.Fatalf("existing destination: got %v, want os.ErrExist", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "old" {
		t.Fatalf("destination changed: %q err=%v", got, err)
	}
	if got, err := os.ReadFile(src); err != nil || string(got) != "new" {
		t.Fatalf("source must survive conflict: %q err=%v", got, err)
	}
	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	if err := renameNoReplace(src, dst); err != nil {
		t.Fatalf("renameNoReplace after removing destination: %v", err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "new" {
		t.Fatalf("destination after move: %q err=%v", got, err)
	}
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("source should be gone after move, err=%v", err)
	}
}
