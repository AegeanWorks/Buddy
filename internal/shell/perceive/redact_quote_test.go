package perceive_test

import (
	"strings"
	"testing"

	"buddy/internal/shell/perceive"
)

func TestRedactSensitiveQuotedAssignmentLeaks(t *testing.T) {
	cases := []struct {
		in   string
		leak string
	}{
		{"api_key: \"" + "hunter2 and more", "hunter2"},
		{"token: \"a\\\"" + "b c\"", "b c"},
	}
	for _, tc := range cases {
		got := perceive.RedactSensitive(tc.in)
		if got != "[REDACTED]" || strings.Contains(got, tc.leak) {
			t.Fatalf("RedactSensitive(%q) = %q, want full redaction", tc.in, got)
		}
	}
}
