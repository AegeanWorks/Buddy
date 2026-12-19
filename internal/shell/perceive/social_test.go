package perceive_test

import (
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/perceive"
)

func TestSocialSenseProvenanceAndLazyDir(t *testing.T) {
	w := t.TempDir()
	p := perceive.NewSocial(w, config.Default())
	// Missing social dir is a quiet optional channel, not a halt.
	if evs := p.Sense(); len(evs) != 0 {
		t.Fatalf("missing social dir should be quiet, got %v", evs)
	}
	dir := filepath.Join(w, "social", "inbox")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "peer-a__hello.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("expected 1 social perceived, got %d: %v", len(evs), evs)
	}
	got, ok := evs[0].(core.Perceived)
	if !ok || got.Source != "social" || got.From != "peer-a" || got.Hash == "" || got.Size != 2 || !got.IsNovel {
		t.Fatalf("unexpected social Perceived: %+v", evs[0])
	}
	if again := p.Sense(); len(again) != 0 {
		t.Fatalf("social message should dedupe, got %v", again)
	}
	// Malformed sender prefix normalizes to the safe "unknown" peer.
	if err := os.WriteFile(filepath.Join(dir, "BAD ID__weird.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs = p.Sense()
	if len(evs) != 1 {
		t.Fatalf("expected second message, got %v", evs)
	}
	if got := evs[0].(core.Perceived); got.From != "unknown" || got.Source != "social" {
		t.Fatalf("invalid sender prefix must normalize to unknown: %+v", got)
	}
}

func TestSenseRecoversMissingInboxWithoutRestart(t *testing.T) {
	w := t.TempDir() // no inbox yet
	p := perceive.New(w, config.Default())
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("missing inbox must fail closed, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltPerceive {
		t.Fatalf("expected Halted{HaltPerceive}, got %+v", evs[0])
	}
	// Directory appears later (e.g. recreated before Resume): next Sense resolves it.
	if err := os.MkdirAll(filepath.Join(w, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w, "inbox", "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs = p.Sense()
	if len(evs) != 1 {
		t.Fatalf("recreated inbox should be sensed, got %v", evs)
	}
	if got, ok := evs[0].(core.Perceived); !ok || got.Source != "inbox" || got.Hash == "" {
		t.Fatalf("unexpected event after recovery: %+v", evs[0])
	}
}

func TestSocialSenseSymlinkFailsClosed(t *testing.T) {
	w := t.TempDir()
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(w, "social"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(w, "social", "inbox")); err != nil {
		t.Skip("symlink not permitted on this platform:", err)
	}
	p := perceive.NewSocial(w, config.Default())
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("linked social channel must halt, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltPerceive {
		t.Fatalf("expected Halted{HaltPerceive}, got %+v", evs[0])
	}
}
