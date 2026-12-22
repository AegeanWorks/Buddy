package perceive

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/config"
)

// BenchmarkHashFileCold measures the isolated changed-file ingest work: open,
// streaming SHA-256, secret/PII scan, and preview sanitization for 64 KiB.
func BenchmarkHashFileCold(b *testing.B) {
	dir := b.TempDir()
	inbox := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		b.Fatal(err)
	}
	path := filepath.Join(inbox, "note.txt")
	payload := bytes.Repeat([]byte("abcdefgh"), 8*1024)
	if err := os.WriteFile(path, payload, 0o644); err != nil {
		b.Fatal(err)
	}
	p := New(dir, config.Default())
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, _, err := p.hashFile(path); err != nil {
			b.Fatal(err)
		}
	}
}
