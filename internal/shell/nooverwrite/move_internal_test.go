package nooverwrite

import (
	"os"
	"path/filepath"
	"testing"
)

func TestUnlinkSourceTreatsMissingAsMoved(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "dst")
	if err := os.WriteFile(dst, []byte("committed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := unlinkSource(filepath.Join(dir, "already-gone"), dst); err != nil {
		t.Fatalf("missing source must count as moved: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "committed" {
		t.Fatalf("committed destination changed: %q err=%v", got, err)
	}
}
