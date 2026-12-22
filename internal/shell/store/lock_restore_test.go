package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLockRecordFormat(t *testing.T) {
	cases := []struct {
		in   string
		want int
		ok   bool
	}{
		{"v1:123\n", 123, true},
		{"123", 123, true}, // legacy bare-digit record
		{" 123 ", 123, true},
		{"v1:123", 0, false}, // partial framed write: no trailing newline
		{"v1:12", 0, false},
		{"v1:", 0, false},
		{"v1:0\n", 0, false},
		{"v1:abc\n", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		got, ok := parseLockPID([]byte(c.in))
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("parseLockPID(%q) = (%d,%v), want (%d,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
	if got := lockContent(42); got != "v1:42\n" {
		t.Fatalf("lockContent(42) = %q", got)
	}
}

func TestReleaseReturnsNilAfterSuccessfulRestoreOnReadError(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lockdir")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	l := &Lock{path: path, pid: 42}
	if err := l.Release(); err != nil {
		t.Fatalf("Release returned error after successful restore: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("displaced lock path was not restored: %v", err)
	}
	if leftovers, _ := filepath.Glob(path + ".release-*"); len(leftovers) != 0 {
		t.Fatalf("release left trash files: %v", leftovers)
	}
}

func TestSweepStaleTrashUsesEmbeddedTimestamp(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "lock")
	old := time.Now().Add(-5 * time.Minute)
	freshTrash := fmt.Sprintf("%s.stale-1-%d", path, time.Now().UnixNano())
	if err := os.WriteFile(freshTrash, []byte("fresh"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(freshTrash, old, old); err != nil {
		t.Fatal(err)
	}
	oldTrash := fmt.Sprintf("%s.release-2-%d", path, old.UnixNano())
	if err := os.WriteFile(oldTrash, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	oldTemp := filepath.Join(dir, ".lock-old")
	if err := os.WriteFile(oldTemp, []byte("tmp"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(oldTemp, old, old); err != nil {
		t.Fatal(err)
	}
	sweepStaleTrash(path)
	if _, err := os.Stat(freshTrash); err != nil {
		t.Fatalf("fresh trash with old displaced mtime must survive: %v", err)
	}
	if _, err := os.Stat(oldTrash); !os.IsNotExist(err) {
		t.Fatalf("old embedded-time trash must be swept: %v", err)
	}
	if _, err := os.Stat(oldTemp); !os.IsNotExist(err) {
		t.Fatalf("old publish temp must be swept: %v", err)
	}
}

func TestRestoreDisplacedLock(t *testing.T) {
	t.Run("restores when path is absent", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "lock")
		trash := path + ".stale-1-1"
		if err := os.WriteFile(trash, []byte("200"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := restoreDisplacedLock(path, trash); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(path)
		if err != nil || string(b) != "200" {
			t.Fatalf("displaced lock not restored: %q err=%v", b, err)
		}
		if _, err := os.Stat(trash); !os.IsNotExist(err) {
			t.Fatalf("trash should be removed after restore, err=%v", err)
		}
	})

	t.Run("file fallback refuses to overwrite a concurrently published lock", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "lock")
		if err := os.WriteFile(path, []byte("fresh-owner"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := restoreDisplacedFile(path, []byte("displaced-owner"), 0o644); err == nil {
			t.Fatal("restore fallback must fail closed when the destination exists")
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != "fresh-owner" {
			t.Fatalf("fresh lock was modified by failed fallback restore: %q err=%v", got, err)
		}
	})

	t.Run("file fallback restores when path is absent", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "lock")
		if err := restoreDisplacedFile(path, []byte("displaced-owner"), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || string(got) != "displaced-owner" {
			t.Fatalf("fallback restore wrote %q, want displaced-owner (err=%v)", got, err)
		}
	})

	t.Run("fails closed leaving both locks when path is held", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "lock")
		trash := path + ".stale-1-1"
		if err := os.WriteFile(path, []byte("300"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(trash, []byte("200"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := restoreDisplacedLock(path, trash); err == nil {
			t.Fatal("restore must fail closed when path is held by another owner")
		}
		gotPath, _ := os.ReadFile(path)
		gotTrash, _ := os.ReadFile(trash)
		if string(gotPath) != "300" || string(gotTrash) != "200" {
			t.Fatalf("fail-closed restore modified files: path=%q trash=%q", gotPath, gotTrash)
		}
	})
}
