package store_test

import (
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/shell/store"
)

// Arbitrary bytes written as an events.log must never panic ReadFile; when a
// valid prefix is accepted, its records chain contiguously from seq 1.
func FuzzReadFileArbitraryBytes(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte(`{"seq":1,"type":"Tick","payload":{"ts":1,"dt":1},"prev":"","hash":"x"}`))
	f.Add([]byte("{\"seq\":1"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 8192 {
			return
		}
		dir := t.TempDir()
		path := filepath.Join(dir, "events.log")
		if err := os.WriteFile(path, data, 0o644); err != nil {
			return
		}
		r, err := store.ReadFile(path, store.Base{})
		if err != nil {
			return
		}
		for i, rec := range r.Records {
			if rec.Seq != uint64(i+1) {
				t.Fatalf("valid prefix seq gap at %d: got %d", i, rec.Seq)
			}
		}
		if r.LastSeq != uint64(len(r.Records)) {
			t.Fatalf("LastSeq=%d but accepted %d records", r.LastSeq, len(r.Records))
		}
	})
}
