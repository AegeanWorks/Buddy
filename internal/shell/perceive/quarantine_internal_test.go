package perceive

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSensitiveContentNormalizesFormatAndInvalidBytes(t *testing.T) {
	cases := []string{
		"AKIA\u200bABCDEFGHIJKLMNOP",
		"AKIA" + string([]byte{0xff}) + "ABCDEFGHIJKLMNOP",
		"password\u200b=supersecret",
		"person\u200b@example.com",
	}
	for _, c := range cases {
		if !sensitiveContent([]byte(c)) {
			t.Fatalf("normalized secret/PII not detected: %q", c)
		}
	}
	if sensitiveContent([]byte("ordinary text without secrets")) {
		t.Fatal("plain text flagged as sensitive")
	}
}

func TestSameQuarantineIdentityRejectsDifferentInode(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")
	if err := os.WriteFile(a, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	pre, err := os.Lstat(a)
	if err != nil {
		t.Fatal(err)
	}
	if !sameQuarantineIdentity(pre, a) {
		t.Fatal("same inode rejected")
	}
	if sameQuarantineIdentity(pre, b) {
		t.Fatal("different inode accepted")
	}
	link := filepath.Join(dir, "a-link")
	if err := os.Link(a, link); err == nil && sameQuarantineIdentity(pre, link) {
		t.Fatal("multi-link candidate accepted")
	}
}
