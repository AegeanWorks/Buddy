package perceive_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/perceive"
)

// Arbitrary inbox bytes must never panic Sense, and a Perceived event's
// memory-only preview must never leak into its encoded payload.
func FuzzSenseArbitraryBytes(f *testing.F) {
	f.Add([]byte("hello world"))
	f.Add([]byte("password=secret a@b.com"))
	f.Add([]byte{0xff, 0xfe, 0x00, 0x01, 0x02})
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64*1024 {
			return
		}
		dir := t.TempDir()
		inbox := filepath.Join(dir, "inbox")
		if err := os.MkdirAll(inbox, 0o755); err != nil {
			return
		}
		if err := os.WriteFile(filepath.Join(inbox, "fuzz.bin"), data, 0o644); err != nil {
			return
		}
		evs := perceive.New(dir, config.Default()).Sense()
		for _, ev := range evs {
			p, ok := ev.(core.Perceived)
			if !ok {
				continue
			}
			_, payload, err := core.Encode(p)
			if err != nil {
				t.Fatalf("encode Perceived: %v", err)
			}
			s := string(payload)
			if strings.Contains(s, `"preview"`) {
				t.Fatalf("preview field leaked into payload: %s", s)
			}
			if p.Preview != "" && strings.Contains(s, p.Preview) {
				t.Fatalf("preview content leaked into payload: %s", s)
			}
		}
	})
}
