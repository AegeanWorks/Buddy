package perceive

import (
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/config"
)

func TestHashFileRejectsPathOutsideRoot(t *testing.T) {
	w := t.TempDir()
	if err := os.MkdirAll(filepath.Join(w, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := New(w, config.Default())
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := p.hashFile(outside); err == nil {
		t.Fatal("hashFile must reject a path outside the channel root")
	}
}

func TestQuarantineRejectsSourceOutsideRoot(t *testing.T) {
	w := t.TempDir()
	if err := os.MkdirAll(filepath.Join(w, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := New(w, config.Default())
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside content"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p.quarantine(outside, "outside.txt") {
		t.Fatal("quarantine must refuse a source outside the channel root")
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside file must remain untouched: %v", err)
	}
}
