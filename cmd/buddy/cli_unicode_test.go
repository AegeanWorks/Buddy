package main

import (
	"strings"
	"testing"
)

func TestCLIOneLineSanitizesUnicodeControls(t *testing.T) {
	in := "a\u202eb\u2028c\u200bd\ufeff\xff"
	got := cliOneLine(in, 100)
	if got != "ab cd" {
		t.Fatalf("cliOneLine(%q) = %q, want %q", in, got, "ab cd")
	}
	for _, bad := range []string{"\u202e", "\u2028", "\u200b", "\ufeff", "\xff"} {
		if strings.Contains(got, bad) {
			t.Fatalf("cliOneLine leaked %q in %q", bad, got)
		}
	}
}
