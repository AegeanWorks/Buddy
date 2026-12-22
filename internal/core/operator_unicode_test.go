package core_test

import (
	"testing"

	"buddy/internal/core"
)

func TestCleanOperatorTextRejectsUnicodeControls(t *testing.T) {
	if cleaned, ok := core.CleanGoalText("  plain goal text  "); !ok || cleaned != "plain goal text" {
		t.Fatalf("plain text = %q, %v", cleaned, ok)
	}
	bad := []string{
		"goal\u202e",
		"goal\u200b",
		"goal\ufeff",
		"goal\u2028more",
		"goal\u2029more",
		string([]byte{'g', 0xff}),
	}
	for _, s := range bad {
		if _, ok := core.CleanGoalText(s); ok {
			t.Fatalf("CleanGoalText accepted %q", s)
		}
		if _, ok := core.CleanMemoryText(s); ok {
			t.Fatalf("CleanMemoryText accepted %q", s)
		}
	}
}
