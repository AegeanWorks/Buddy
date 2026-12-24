package effect_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/shell/effect"
)

func TestArtifactCheckBoundsHashing(t *testing.T) {
	world := t.TempDir()
	jdir := filepath.Join(world, "journal")
	if err := os.MkdirAll(jdir, 0o755); err != nil {
		t.Fatal(err)
	}

	// A normal artifact still matches.
	small := filepath.Join(jdir, "e-00000000000000a1.md")
	body := []byte("small journal body\n")
	if err := os.WriteFile(small, body, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(body)
	smallHash := hex.EncodeToString(sum[:])
	if !effect.ArtifactMatches(small, smallHash) {
		t.Fatal("small artifact did not match")
	}
	if matched, denied := effect.ArtifactCheck(world, small, smallHash); !matched || denied {
		t.Fatalf("small ArtifactCheck = matched=%v denied=%v", matched, denied)
	}

	// An oversized planted file at the planned path is rejected without being
	// hashed to completion (classified as a plain mismatch; boot halts on it).
	big := filepath.Join(jdir, "e-00000000000000a2.md")
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), effect.MaxArtifactBytes+1), 0o644); err != nil {
		t.Fatal(err)
	}
	bigData, err := os.ReadFile(big)
	if err != nil {
		t.Fatal(err)
	}
	bigSum := sha256.Sum256(bigData)
	bigHash := hex.EncodeToString(bigSum[:])
	if effect.ArtifactMatches(big, bigHash) {
		t.Fatal("oversize artifact matched (must be rejected by MaxArtifactBytes cap)")
	}
	if matched, denied := effect.ArtifactCheck(world, big, bigHash); matched || denied {
		t.Fatalf("oversize ArtifactCheck = matched=%v denied=%v, want plain mismatch", matched, denied)
	}
	// Maximum allowed size still matches.
	edge := filepath.Join(jdir, "e-00000000000000a3.md")
	edgeData := bytes.Repeat([]byte("y"), effect.MaxArtifactBytes)
	if err := os.WriteFile(edge, edgeData, 0o644); err != nil {
		t.Fatal(err)
	}
	edgeSum := sha256.Sum256(edgeData)
	if !effect.ArtifactMatches(edge, hex.EncodeToString(edgeSum[:])) {
		t.Fatal("max-size artifact did not match")
	}
}
