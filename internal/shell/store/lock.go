package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Lock struct {
	path string
	pid  int
}

func readLockPID(path string) (pid int, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// publishLock atomically creates path containing pid: write a temp file, then
// link it into place (link fails with EEXIST if the lock exists, and unlike
// rename it never overwrites). The target content is complete at the moment it
// becomes visible, closing the empty-lock publishing race.
func publishLock(path string, pid int) (bool, error) {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".lock-*")
	if err != nil {
		return false, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(strconv.Itoa(pid)); err != nil {
		_ = tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	if err := os.Link(tmpName, path); err != nil {
		if os.IsExist(err) {
			return false, nil
		}
		// Filesystem without hard links: fall back to an exclusive create and
		// write; the empty-window is guarded by the age check below.
		f, ferr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if ferr != nil {
			if os.IsExist(ferr) {
				return false, nil
			}
			return false, ferr
		}
		if _, werr := f.WriteString(strconv.Itoa(pid)); werr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return false, werr
		}
		if cerr := f.Close(); cerr != nil {
			_ = os.Remove(path)
			return false, cerr
		}
		return true, nil
	}
	return true, nil
}

// AcquireLock takes an exclusive state-dir lock. A lock left by a crashed process
// (its PID no longer alive) is reclaimed instead of bricking the state dir. The
// lock file records the owner PID so Release cannot remove another process's lock.
func AcquireLock(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	me := os.Getpid()
	for attempt := 0; attempt < 5; attempt++ {
		ok, err := publishLock(path, me)
		if err != nil {
			return nil, err
		}
		if ok {
			return &Lock{path: path, pid: me}, nil
		}
		pid, parsed := readLockPID(path)
		if parsed {
			if pid == me || processAlive(pid) {
				return nil, fmt.Errorf("already running: lock %s held by pid %d", path, pid)
			}
		} else {
			// Corrupt/empty lock: give a concurrent creator a moment to publish,
			// and only reclaim once the file is also not fresh. A future mtime
			// (clock jump) counts as stale, never as fresh forever.
			if info, statErr := os.Stat(path); statErr == nil {
				if age := time.Since(info.ModTime()); age >= 0 && age < 2*time.Second {
					time.Sleep(50 * time.Millisecond)
					continue
				}
			}
		}
		// Stale lock (dead owner, corrupt, or aged empty): reclaim and retry.
		if rmErr := os.Remove(path); rmErr != nil && !os.IsNotExist(rmErr) {
			return nil, fmt.Errorf("stale lock %s could not be reclaimed: %w", path, rmErr)
		}
	}
	return nil, fmt.Errorf("already running: lock %s exists", path)
}

// Release removes the lock only if this process still owns it. When ownership
// cannot be proven the lock is left in place rather than risking another owner's.
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	pid, ok := readLockPID(l.path)
	if !ok {
		if _, err := os.Stat(l.path); err != nil {
			return nil // already gone
		}
		return nil // unreadable owner: fail safe, do not remove
	}
	if pid != l.pid {
		return nil
	}
	if err := os.Remove(l.path); err != nil && !os.IsNotExist(err) {
		// Retry briefly: on Windows a just-closed handle can linger.
		time.Sleep(10 * time.Millisecond)
		if pid2, ok2 := readLockPID(l.path); ok2 && pid2 != l.pid {
			return nil
		}
		if err2 := os.Remove(l.path); err2 != nil && !os.IsNotExist(err2) {
			return err2
		}
	}
	return nil
}
