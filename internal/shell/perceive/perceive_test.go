package perceive_test

import (
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/perceive"
)

func world(t *testing.T) string {
	t.Helper()
	w := t.TempDir()
	if err := os.MkdirAll(filepath.Join(w, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestSenseRegularFile(t *testing.T) {
	w := world(t)
	if err := os.WriteFile(filepath.Join(w, "inbox", "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, config.Default())
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("expected 1 perceived, got %d", len(evs))
	}
	if _, ok := evs[0].(core.Perceived); !ok {
		t.Fatalf("expected Perceived, got %T", evs[0])
	}
}

func TestSenseDeduplicates(t *testing.T) {
	w := world(t)
	os.WriteFile(filepath.Join(w, "inbox", "a.txt"), []byte("hi"), 0o644)
	p := perceive.New(w, config.Default())
	if n := len(p.Sense()); n != 1 {
		t.Fatalf("first sense: %d", n)
	}
	if n := len(p.Sense()); n != 0 {
		t.Fatalf("second sense should dedupe, got %d", n)
	}
}

func TestSenseRefusesOversize(t *testing.T) {
	w := world(t)
	cfg := config.Default()
	cfg.MaxBytesPerFile = 4
	if err := os.WriteFile(filepath.Join(w, "inbox", "big.txt"), []byte("way too long"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, cfg)
	if n := len(p.Sense()); n != 0 {
		t.Fatalf("oversize file should be skipped, got %d", n)
	}
}

func TestSenseRefusesSymlink(t *testing.T) {
	w := world(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(w, "inbox", "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlink not permitted on this platform:", err)
	}
	p := perceive.New(w, config.Default())
	if n := len(p.Sense()); n != 0 {
		t.Fatalf("symlink must be refused, got %d", n)
	}
}
