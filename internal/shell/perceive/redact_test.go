package perceive_test

import (
	"strings"
	"testing"

	"buddy/internal/shell/perceive"
)

// Synthetic fixtures are concatenated so static secret scanners do not treat
// this test source as containing live credentials.
func TestRedactSensitiveReplacements(t *testing.T) {
	email := "contact " + "person" + "@example.com" + " now"
	dbURL := "db postgres://user:pass" + "word@db.example.com/app end"
	pem := "before\n-----BEGIN RSA " + "PRIVATE KEY-----\nMIIEbodyline\n-----END RSA " + "PRIVATE KEY-----\nafter"
	cases := []struct {
		name string
		in   string
		raw  string
		want string
	}{
		{
			name: "password-assignment",
			in:   "prefix " + "pass" + "word=supersecretvalue suffix",
			raw:  "supersecretvalue",
			want: "prefix [REDACTED] suffix",
		},
		{name: "email", in: email, raw: "person", want: "contact [REDACTED] now"},
		{name: "db-url", in: dbURL, raw: "password", want: "db [REDACTED] end"},
		{
			name: "bearer",
			in:   "auth Bear" + "er abcdefghijklmnopqrstuvwxyz012345 end",
			raw:  "abcdefghijklmnopqrstuvwxyz012345",
			want: "auth [REDACTED] end",
		},
		{
			name: "quoted-assignment",
			in:   `prefix api_key: "super` + ` secret value" suffix`,
			raw:  "secret value",
			want: "prefix [REDACTED] suffix",
		},
		{
			name: "single-quoted-assignment",
			in:   "prefix token='value with spaces' suffix",
			raw:  "value with spaces",
			want: "prefix [REDACTED] suffix",
		},
		{
			name: "pem-block",
			in:   pem,
			raw:  "MIIEbodyline",
			want: "before\n[REDACTED]\nafter",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := perceive.RedactSensitive(tc.in)
			if got != tc.want {
				t.Fatalf("RedactSensitive(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if strings.Contains(got, tc.raw) || !strings.Contains(got, "[REDACTED]") {
				t.Fatalf("redaction failed: %q", got)
			}
			if tc.name == "pem-block" && strings.Contains(got, "PRIVATE KEY") {
				t.Fatalf("PEM block leaked: %q", got)
			}
		})
	}
	plain := "ordinary note with no sensitive material"
	if got := perceive.RedactSensitive(plain); got != plain {
		t.Fatalf("plain text changed: %q", got)
	}
}
