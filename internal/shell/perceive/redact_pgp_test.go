package perceive_test

import (
	"strings"
	"testing"

	"buddy/internal/shell/perceive"
)

func TestRedactAndDetectArmoredKeysAndCredentialedURLs(t *testing.T) {
	pgp := "before\n-----BEGIN PGP " + "PRIVATE KEY BLOCK-----\nMIIEpgpbody\n-----END PGP " + "PRIVATE KEY BLOCK-----\nafter"
	if got := perceive.RedactSensitive(pgp); got != "before\n[REDACTED]\nafter" {
		t.Fatalf("PGP redaction = %q", got)
	}
	if strings.Contains(perceive.RedactSensitive(pgp), "MIIEpgpbody") {
		t.Fatal("PGP body leaked")
	}
	httpURL := "prefix https://user:pa" + "ss@example.com/x suffix"
	if got := perceive.RedactSensitive(httpURL); got != "prefix [REDACTED] suffix" {
		t.Fatalf("credentialed HTTP URL redaction = %q", got)
	}
	cases := []string{pgp, httpURL}
	for _, text := range cases {
		if got := classifyOne(t, "prefix\n"+text+"\nsuffix\n"); got != "sensitive_unclassified" {
			t.Fatalf("detector did not classify credential sample: %q", got)
		}
	}
}
