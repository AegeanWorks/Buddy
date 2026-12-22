package perceive_test

import (
	"testing"

	"buddy/internal/shell/perceive"
)

func TestRedactSensitiveNormalizesFormatAndInvalidUTF8(t *testing.T) {
	for _, gap := range []string{"\u200b", "\u2060", string([]byte{0xff})} {
		in := "key AKIA" + gap + "ABCDEFGHIJKLMNOP end"
		if got := perceive.RedactSensitive(in); got != "key [REDACTED] end" {
			t.Fatalf("RedactSensitive(%q) = %q, want redacted secret", in, got)
		}
	}
}
