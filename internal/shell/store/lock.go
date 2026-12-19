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

// lockContent is the framed lock record. The "v1:" prefix and the trailing
// newline make a crash-partial write unparseable (so the age-grace reclaim path
// handles it) instead of looking like a shorter, valid PID.
func lockContent(pid int) string {
	return "v1:" + strconv.Itoa(pid) + "\n"
}

// parseLockPID extracts the owner PID from lock file bytes. New writers emit the
// framed "v1:<pid>\n" record; a legacy bare-digit record is still accepted.
func parseLockPID(b []byte) (pid int, ok bool) {
	s := string(b)
	if strings.HasPrefix(s, "v1:") {
		body, complete := strings.CutSuffix(s, "\n")
		if !complete {
			return 0, false
		}
		n, err := strconv.Atoi(strings.TrimPrefix(body, "v1:"))
		if err != nil || n <= 0 {
			return 0, false
		}
		return n, true
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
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
	if _, err := tmp.WriteString(lockContent(pid)); err != nil {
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
		if _, werr := f.WriteString(lockContent(pid)); werr != nil {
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
		if cur, rerr := os.ReadFile(path); rerr != nil || string(cur) != lockContent(pid) {
			removeOwnLock(path, pid)
			return false, nil
		}
		return true, nil
	}
	return true, nil
}

// removeOwnLock removes path only when its content is still empty or a prefix
// of our own framed record (a crash-partial write by us): a failed fallback
// publish must never delete another process's lock.
func removeOwnLock(path string, pid int) {
	cur, err := os.ReadFile(path)
	if err != nil {
		return
	}
	want := lockContent(pid)
	if len(cur) == 0 || strings.HasPrefix(want, string(cur)) {
		_ = os.Remove(path)
	}
}

// sweepStaleTrash removes leftover .stale-* reclaim trash, .release-* release
// trash and .lock-* publish temp files older than a minute (a crash between
// create/rename and remove must not accumulate forever).
func sweepStaleTrash(path string) {
	dir := filepath.Dir(path)
	for _, pat := range []string{path + ".stale-*", path + ".release-*", filepath.Join(dir, ".lock-*")} {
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

// restoreDisplacedLock puts a lock file that was displaced during stale reclaim
// back at path. Hard link is exclusive and never overwrites; where hard links
// are unsupported and path is still absent, a guarded rename restores it. On
// any failure the displaced lock is left in trash and the caller fails closed.
func restoreDisplacedLock(path, trash string) error {
	lerr := os.Link(trash, path)
	if lerr == nil {
		_ = os.Remove(trash)
		return nil
	}
	if _, serr := os.Stat(path); os.IsNotExist(serr) {
		if rerr := os.Rename(trash, path); rerr != nil {
			return fmt.Errorf("stale lock %s could not be restored: %w", path, rerr)
		}
		return nil
	} else if serr != nil {
		return fmt.Errorf("stale lock %s restore uncertain: %w", path, serr)
	}
	return fmt.Errorf("stale lock %s reclaim displaced a lock while path is held by another owner: %w", path, lerr)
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
		got, gerr := os.ReadFile(trash)
		if gerr != nil {
			return nil, fmt.Errorf("stale lock %s reclaim could not read displaced lock: %w", path, gerr)
		}
		if string(got) != string(before) {
			// Another acquirer replaced the lock in the gap: the renamed file is
			// another owner's lock, never the stale snapshot. Restore it atomically
			// (hard link never overwrites) or fail closed; never delete it.
			if rerr := restoreDisplacedLock(path, trash); rerr != nil {
				return nil, rerr
			}
			continue
		}
		_ = os.Remove(trash)
	}
	return nil, fmt.Errorf("already running: lock %s exists", path)
}

// Release removes the lock only if this process still owns it. Compare-and-
// remove: atomically displace the lock to an owner-tagged trash name, verify
// the moved content is still ours, then delete; if another owner replaced it in
// the gap, restore that lock instead of deleting it.
func (l *Lock) Release() error {
	if l == nil {
		return nil
	}
	trash := fmt.Sprintf("%s.release-%d-%d", l.path, l.pid, time.Now().UnixNano())
	if err := os.Rename(l.path, trash); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	got, rerr := os.ReadFile(trash)
	if rerr != nil {
		if rerr2 := restoreDisplacedLock(l.path, trash); rerr2 != nil {
			return rerr2
		}
		return nil
	}
	if pid, ok := parseLockPID(got); ok && pid == l.pid {
		return os.Remove(trash)
	}
	// Not ours (a different owner replaced the lock between our read and rename):
	// put it back and never delete it. If restore fails the displaced lock is
	// left for fail-closed handling.
	if rerr := restoreDisplacedLock(l.path, trash); rerr != nil {
		return rerr
	}
	return nil
}
