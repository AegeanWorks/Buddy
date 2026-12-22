package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFreshCorruptLockReclaimedAfterGrace(t *testing.T) {
	oldGrace, oldPoll := corruptLockGrace, corruptLockPoll
	corruptLockGrace, corruptLockPoll = 40*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		corruptLockGrace, corruptLockPoll = oldGrace, oldPoll
	})
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, []byte("v1:12"), 0o644); err != nil {
		t.Fatal(err)
	}
	l, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("fresh corrupt lock should be reclaimed after grace: %v", err)
	}
	_ = l.Release()
}

func TestFutureSkewedCorruptLockReclaimedAfterGrace(t *testing.T) {
	oldGrace, oldPoll := corruptLockGrace, corruptLockPoll
	corruptLockGrace, corruptLockPoll = 30*time.Millisecond, 5*time.Millisecond
	t.Cleanup(func() {
		corruptLockGrace, corruptLockPoll = oldGrace, oldPoll
	})
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, []byte("v1:12"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(25 * time.Millisecond)
	if err := os.Chtimes(path, future, future); err != nil {
		t.Fatal(err)
	}
	l, err := AcquireLock(path)
	if err != nil {
		t.Fatalf("future-skewed corrupt lock should be reclaimed after grace: %v", err)
	}
	_ = l.Release()
}

func TestCorruptLockGraceResetsWhenLockReplaced(t *testing.T) {
	oldGrace, oldPoll := corruptLockGrace, corruptLockPoll
	oldNow, oldSleep := lockNow, lockSleep
	corruptLockGrace, corruptLockPoll = 200*time.Millisecond, 5*time.Millisecond
	path := filepath.Join(t.TempDir(), "lock")
	now := time.Now()
	var waits int
	var writeErr error
	lockNow = func() time.Time { return now }
	lockSleep = func(d time.Duration) {
		now = now.Add(d)
		waits++
		if waits == 10 {
			writeErr = os.WriteFile(path, []byte("v1:13"), 0o644)
			if writeErr == nil {
				writeErr = os.Chtimes(path, now, now)
			}
		}
	}
	t.Cleanup(func() {
		corruptLockGrace, corruptLockPoll = oldGrace, oldPoll
		lockNow, lockSleep = oldNow, oldSleep
	})
	if err := os.WriteFile(path, []byte("v1:12"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	start := now
	l, err := AcquireLock(path)
	elapsed := now.Sub(start)
	if writeErr != nil {
		t.Fatalf("replace corrupt lock: %v", writeErr)
	}
	if err != nil {
		t.Fatalf("replaced fresh corrupt lock should be reclaimed after a fresh grace: %v", err)
	}
	_ = l.Release()
	if waits < 10 {
		t.Fatalf("replacement did not happen while waiting: waits=%d", waits)
	}
	if elapsed < 240*time.Millisecond {
		t.Fatalf("replacement did not receive a fresh grace window: acquire took %v", elapsed)
	}
}

func TestCorruptLockWaitBoundedWhenReplaced(t *testing.T) {
	oldGrace, oldPoll := corruptLockGrace, corruptLockPoll
	oldNow, oldSleep := lockNow, lockSleep
	corruptLockGrace, corruptLockPoll = 30*time.Millisecond, 5*time.Millisecond
	path := filepath.Join(t.TempDir(), "lock")
	now := time.Now()
	var waits int
	var writeErr error
	lockNow = func() time.Time { return now }
	lockSleep = func(d time.Duration) {
		now = now.Add(d)
		waits++
		if waits <= 60 {
			writeErr = os.WriteFile(path, []byte(fmt.Sprintf("v1:%d", 100+waits)), 0o644)
			if writeErr == nil {
				writeErr = os.Chtimes(path, now, now)
			}
		}
	}
	t.Cleanup(func() {
		corruptLockGrace, corruptLockPoll = oldGrace, oldPoll
		lockNow, lockSleep = oldNow, oldSleep
	})
	if err := os.WriteFile(path, []byte("v1:12"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, now, now); err != nil {
		t.Fatal(err)
	}
	start := now
	l, err := AcquireLock(path)
	elapsed := now.Sub(start)
	if writeErr != nil {
		t.Fatalf("rewrite corrupt lock: %v", writeErr)
	}
	if err == nil {
		if l != nil {
			_ = l.Release()
		}
		t.Fatalf("repeatedly replaced fresh corrupt lock should fail closed after a bounded wait, elapsed=%v", elapsed)
	}
	if !strings.Contains(err.Error(), "keeps being replaced") {
		t.Fatalf("unexpected error: %v", err)
	}
	if elapsed > time.Duration(corruptLockMaxGraceWindows)*corruptLockGrace+2*corruptLockPoll {
		t.Fatalf("grace wait was not bounded: %v", elapsed)
	}
	if waits >= 60 {
		t.Fatalf("old unbounded loop ran until the rewriter stopped: waits=%d", waits)
	}
}

func TestVerifyFallbackLockFailsClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	if err := os.WriteFile(path, []byte(lockContent(999999)), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyFallbackLock(path, os.Getpid()); err == nil {
		t.Fatal("changed lock content accepted")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("mismatch removed another owner's lock: %v", err)
	}
	if err := os.WriteFile(path, []byte(lockContent(os.Getpid())), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyFallbackLock(path, os.Getpid()); err != nil {
		t.Fatalf("own lock rejected: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := verifyFallbackLock(path, os.Getpid()); err == nil {
		t.Fatal("missing lock accepted")
	}
}
