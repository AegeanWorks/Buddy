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

// parseLockPID extracts the owner PID from lock file bytes.
func parseLockPID(b []byte) (pid int, ok bool) {
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func readLockPID(path string) (pid int, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	return parseLockPID(b)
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
			removeOwnLock(path, pid)
			return false, werr
		}
		if cerr := f.Close(); cerr != nil {
			removeOwnLock(path, pid)
			return false, cerr
		}
		// Verify we still own the path: on a filesystem without hard links the
		// lock is visible while empty, so another acquirer could have reclaimed
		// and republished it before our write landed. Never report success in
		// that case (and never remove the other owner's content).
		if cur, rerr := os.ReadFile(path); rerr != nil || string(cur) != strconv.Itoa(pid) {
			removeOwnLock(path, pid)
			return false, nil
		}
		return true, nil
	}
	return true, nil
}

// removeOwnLock removes path only when its content is still empty or exactly our
// own pid: a failed fallback publish must never delete another process's lock
// (a prefix match could collide with a different PID that starts with the same
// digits, or with another owner's partially written file).
func removeOwnLock(path string, pid int) {
	cur, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if len(cur) == 0 || string(cur) == strconv.Itoa(pid) {
		_ = os.Remove(path)
	}
}

// sweepStaleTrash removes leftover .stale-* reclaim trash files and .lock-*
// publish temp files older than a minute (a crash between create/rename and
// remove must not accumulate forever).
func sweepStaleTrash(path string) {
	dir := filepath.Dir(path)
	for _, pat := range []string{path + ".stale-*", filepath.Join(dir, ".lock-*")} {
		matches, err := filepath.Glob(pat)
		if err != nil {
			continue
		}
		for _, m := range matches {
			if info, err := os.Stat(m); err == nil && time.Since(info.ModTime()) > time.Minute {
				_ = os.Remove(m)
			}
		}
	}
}

// AcquireLock takes an exclusive state-dir lock. A lock left by a crashed process
// (its PID no longer alive) is reclaimed instead of bricking the state dir. The
// lock file records the owner PID so Release cannot remove another process's lock.
func AcquireLock(path string) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	sweepStaleTrash(path)
	me := os.Getpid()
	for attempt := 0; attempt < 5; attempt++ {
		ok, err := publishLock(path, me)
		if err != nil {
			return nil, err
		}
		if ok {
			return &Lock{path: path, pid: me}, nil
		}
		// Snapshot the stale lock before reclaiming it (pid + content + identity
		// from the SAME read so validation cannot desync).
		before, _ := os.ReadFile(path)
		pid, parsed := parseLockPID(before)
		if parsed {
			if pid == me || processAlive(pid) {
				return nil, fmt.Errorf("already running: lock %s held by pid %d", path, pid)
			}
		} else {
			// Corrupt/empty lock: give a concurrent creator a moment to publish,
			// and only reclaim once the file is also not fresh. Clock skew (mtime
			// in the future) gets the same grace, but a file far in the future is
			// still stale (absolute age is used).
			if info, statErr := os.Stat(path); statErr == nil {
				if age := time.Since(info.ModTime()); age > -2*time.Second && age < 2*time.Second {
					time.Sleep(50 * time.Millisecond)
					continue
				}
			}
		}
		// Re-validate immediately before removing: if another acquirer already
		// reclaimed the stale lock and published its own live PID, do NOT delete
		// its fresh lock (that would let two processes both believe they own the
		// state dir). If the content changed or its pid is now alive, retry the
		// acquire loop instead.
		now, _ := os.ReadFile(path)
		if string(now) != string(before) {
			continue
		}
		if pidNow, okNow := readLockPID(path); okNow && (pidNow == me || processAlive(pidNow)) {
			return nil, fmt.Errorf("already running: lock %s held by pid %d", path, pidNow)
		}
		// Compare-and-remove: rename is atomic, then verify the moved file is
		// still the stale lock we validated. If another acquirer replaced it in
		// the gap, put the fresh lock back and retry instead of deleting it.
		trash := fmt.Sprintf("%s.stale-%d-%d", path, me, time.Now().UnixNano())
		if rerr := os.Rename(path, trash); rerr != nil {
			if os.IsNotExist(rerr) {
				continue
			}
			return nil, fmt.Errorf("stale lock %s could not be reclaimed: %w", path, rerr)
		}
		got, _ := os.ReadFile(trash)
		if string(got) != string(before) {
			// Another acquirer replaced the lock in the gap: put its lock back.
			// Link fails when path already exists (already republished) or on
			// filesystems without hard links; only then try a guarded rename.
			_, serr := os.Stat(path)
			switch {
			case os.Link(trash, path) == nil || os.IsExist(serr):
				_ = os.Remove(trash)
			case os.IsNotExist(serr):
				if rerr := os.Rename(trash, path); rerr != nil {
					// Leave trash in place; fail closed rather than lose the lock.
					return nil, fmt.Errorf("stale lock %s could not be restored: %w", path, rerr)
				}
			case serr != nil:
				// Stat error: uncertain whether path exists; leave trash and fail closed.
				return nil, fmt.Errorf("stale lock %s restore uncertain: %w", path, serr)
			default:
				// path exists (another owner published): safe to drop the displaced trash.
				_ = os.Remove(trash)
			}
			continue
		}
		_ = os.Remove(trash)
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
		// Retry briefly: on Windows a just-closed handle can linger. Re-confirm
		// ownership; if it cannot be read, fail safe (do not remove).
		time.Sleep(10 * time.Millisecond)
		pid2, ok2 := readLockPID(l.path)
		if !ok2 {
			if _, serr := os.Stat(l.path); os.IsNotExist(serr) {
				return nil
			}
			return nil // ownership unconfirmed: leave the lock in place
		}
		if pid2 != l.pid {
			return nil
		}
		if err2 := os.Remove(l.path); err2 != nil && !os.IsNotExist(err2) {
			return err2
		}
	}
	return nil
}
