package perceive_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/perceive"
)

func classifyOne(t *testing.T, content string) string {
	t.Helper()
	w := t.TempDir()
	dir := filepath.Join(w, "inbox")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "item.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := perceive.New(w, config.Default()).Sense()
	if len(evs) != 1 {
		t.Fatalf("expected 1 event, got %v", evs)
	}
	return evs[0].(core.Perceived).Classification
}

// Synthetic fixtures built by concatenation so static secret scanners do not
// treat this test source as containing a live credential.
func TestBroaderSecretAndPIIDetectors(t *testing.T) {
	positives := map[string]string{
		"slack":        "xox" + "b-1234567890abcdef",
		"jwt":          "eyJ" + "hbGciOiJIUzI1NiJ9.eyJ" + "zdWIiOiIxMjM0NTY3ODkwIn0." + "SflKxwRJSMeKKF2QT4fwpM",
		"google":       "AI" + "zaSyA" + "1234567890abcdefghijklmnopqrstuvw",
		"stripe":       "sk_" + "live_" + "1234567890abcdefghijklmnop",
		"dburl":        "postgres://user:pass" + "word@db.example.com/app",
		"bearer":       "Bear" + "er abcdefghijklmnopqrstuvwxyz012345",
		"bearer-mixed": "bEa" + "ReR abcdefghijklmnopqrstuvwxyz012345",
		"email":        "person" + "@example.com",
		"password":     "pass" + "word=hunter2",
	}
	for name, text := range positives {
		t.Run(name, func(t *testing.T) {
			if got := classifyOne(t, "prefix\n"+text+"\nsuffix\n"); got != "sensitive_unclassified" {
				t.Fatalf("expected sensitive_unclassified, got %q", got)
			}
		})
	}
	negatives := []string{
		"ordinary note with no secrets",
		"eyJshort not a jwt",
		"xoxo greeting",
		"postgres://example.com/app",
		"sk_other_12345678901234567890",
		"Bearer short",
	}
	for i, text := range negatives {
		t.Run(fmt.Sprintf("negative-%d", i), func(t *testing.T) {
			if got := classifyOne(t, text); got != "" {
				t.Fatalf("plain content must not be flagged, got %q for %q", got, text)
			}
		})
	}
}
