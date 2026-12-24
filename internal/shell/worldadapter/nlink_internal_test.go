package worldadapter

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinkInspectionFailsClosedOnErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	if !hasMultipleLinksPath(missing) {
		t.Fatal("hasMultipleLinksPath(missing) = false, want fail-closed true")
	}
	// A closed file's descriptor cannot be inspected: must fail closed.
	path := filepath.Join(t.TempDir(), "file.json")
	if err := os.WriteFile(path, []byte(`{"schema":1,"id":"ok"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if hasMultipleLinksFile(f) {
		t.Fatal("single-link open file wrongly flagged as multi-link")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if !hasMultipleLinksFile(f) {
		t.Fatal("hasMultipleLinksFile(closed) = false, want fail-closed true")
	}
}
