package perceive_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/shell/perceive"
)

// BenchmarkSenseUnchangedInbox measures the steady-state cost of a tick's Sense()
// when the inbox holds 200 unchanged files. This is the hot path the stat-first
// change targeted: before it, every file was re-hashed every tick.
func BenchmarkSenseUnchangedInbox(b *testing.B) {
	dir := b.TempDir()
	inbox := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		b.Fatal(err)
	}
	payload := bytes.Repeat([]byte("abcdefgh"), 2048) // 16 KiB per file
	for i := 0; i < 200; i++ {
		name := filepath.Join(inbox, fmt.Sprintf("note-%03d.txt", i))
		if err := os.WriteFile(name, payload, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.FilesPerScan = 1000 // examine the whole inbox
	p := perceive.New(dir, cfg)
	_ = p.Sense() // warm: first scan emits/hashes everything

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = p.Sense()
	}
}

// BenchmarkSenseColdIngest measures the changed-file path: every iteration
// bumps the file's mtime so stat-first opens + streams SHA-256 + scans it.
func BenchmarkSenseColdIngest(b *testing.B) {
	dir := b.TempDir()
	inbox := filepath.Join(dir, "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		b.Fatal(err)
	}
	payload := bytes.Repeat([]byte("abcdefgh"), 8*1024) // 64 KiB
	name := filepath.Join(inbox, "changing.txt")
	if err := os.WriteFile(name, payload, 0o644); err != nil {
		b.Fatal(err)
	}
	cfg := config.Default()
	p := perceive.New(dir, cfg)
	_ = p.Sense() // warm state entry

	b.ResetTimer()
	base := time.Now()
	for i := 0; i < b.N; i++ {
		// Distinct mtime signature forces the cold hash/preview/redaction path.
		stamp := base.Add(time.Duration(i+1) * time.Second)
		if err := os.Chtimes(name, stamp, stamp); err != nil {
			b.Fatal(err)
		}
		_ = p.Sense()
	}
}
