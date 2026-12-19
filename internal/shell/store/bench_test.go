package store_test

import (
	"path/filepath"
	"testing"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

// BenchmarkAppendGroupFsync measures one fsynced append (the durable group
// append used for effect/terminal ticks).
func BenchmarkAppendGroupFsync(b *testing.B) {
	dir := b.TempDir()
	s, _, err := store.Open(filepath.Join(dir, "events.log"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ev := core.Tick{Ts: 1, Dt: 1}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := s.AppendGroup([]core.Event{ev}, nil, true); err != nil {
			b.Fatal(err)
		}
	}
}
