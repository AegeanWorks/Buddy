package main

import (
	"strings"
	"testing"
)

func TestCLIErrorCarriesClassAndStableID(t *testing.T) {
	out := cliError("boom", "why text", "fix text", "usage", errorIDUsageUnknown)
	for _, want := range []string{"error: boom", "Why: why text", "Fix: fix text", "Class: usage", "ID: usage.unknown_command"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in %q", want, out)
		}
	}
}
