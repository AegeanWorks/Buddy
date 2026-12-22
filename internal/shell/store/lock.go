package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var (
	corruptLockGrace = 2 * time.Second
	corruptLockPoll  = 50 * time.Millisecond
)

const corruptLockMaxGraceWindows = 5

// Time seams keep the corrupt-lock grace tests deterministic without real sleeps.
var (
	lockNow   = time.Now
	lockSleep = time.Sleep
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
		// and republished it before our write landed. Never report success or
		// remove the path on an uncertain read.
		if verr := verifyFallbackLock(path, pid); verr != nil {
			return false, verr
		}
		return true, nil
	}
	return true, nil
}

func verifyFallbackLock(path string, pid int) error {
	cur, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("lock publish verify %s: %w", path, err)
	}
	if string(cur) != lockContent(pid) {
		return fmt.Errorf("lock publish verify %s: lock content changed", path)
	}
	return nil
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

// trashTimestamp extracts the creation time embedded in .stale-<pid>-<ns> and
// .release-<pid>-<ns> names. Rename preserves the displaced lock's mtime, so
// mtime cannot tell when the trash file itself was created.
func trashTimestamp(path, name string) (time.Time, bool) {
	base := filepath.Base(name)
	lockBase := filepath.Base(path)
	var rest string
	switch {
	case strings.HasPrefix(base, lockBase+".stale-"):
		rest = strings.TrimPrefix(base, lockBase+".stale-")
	case strings.HasPrefix(base, lockBase+".release-"):
		rest = strings.TrimPrefix(base, lockBase+".release-")
	default:
		return time.Time{}, false
	}
	i := strings.LastIndex(rest, "-")
	if i < 0 {
		return time.Time{}, false
	}
	ns, err := strconv.ParseInt(rest[i+1:], 10, 64)
	if err != nil || ns <= 0 {
		return time.Time{}, false
	}
	return time.Unix(0, ns), true
}

// sweepStaleTrash removes leftover .stale-* reclaim trash, .release-* release
// trash and .lock-* publish temp files older than a minute (a crash between
// create/rename and remove must not accumulate forever). Stale/release trash
// is aged by its embedded creation timestamp, not the displaced lock's mtime.
func sweepStaleTrash(path string) {
	dir := filepath.Dir(path)
	for _, pat := range []string{path + ".stale-*", path + ".release-*", filepath.Join(dir, ".lock-*")} {
		matches, err := filepath.Glob(pat)
		if err != nil {
			continue
		}
		for _, m := range matches {
			created, ok := trashTimestamp(path, m)
			if !ok {
				info, statErr := os.Stat(m)
				if statErr != nil {
					continue
				}
				created = info.ModTime()
			}
			if lockNow().Sub(created) > time.Minute {
				_ = os.Remove(m)
			}
		}
	}
}

// restoreDisplacedFile restores a regular lock without clobbering a fresh lock
// published at path: O_EXCL refuses an existing destination, and the content is
// verified after the write. Partial files left by our own failed write are
// removed only while they are still a prefix of the displaced bytes.
func restoreDisplacedFile(path string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm.Perm())
	if err != nil {
		return fmt.Errorf("stale lock %s restore failed: %w", path, err)
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		removePrefixOwned(path, data)
		return fmt.Errorf("stale lock %s restore write failed: %w", path, werr)
	}
	if cerr := f.Close(); cerr != nil {
		removePrefixOwned(path, data)
		return fmt.Errorf("stale lock %s restore close failed: %w", path, cerr)
	}
	got, rerr := os.ReadFile(path)
	if rerr != nil {
		return fmt.Errorf("stale lock %s restore verify failed: %w", path, rerr)
	}
	if string(got) != string(data) {
		return fmt.Errorf("stale lock %s restore verify failed: lock content changed", path)
	}
	return nil
}

func removePrefixOwned(path string, prefix []byte) {
	cur, err := os.ReadFile(path)
	if err != nil {
		return
	}
	if len(cur) == 0 || strings.HasPrefix(string(prefix), string(cur)) {
		_ = os.Remove(path)
	}
}

// restoreDisplacedLock puts a lock file that was displaced during stale reclaim
// back at path. Hard link is exclusive and never overwrites; where hard links
// are unsupported, regular-file restore uses O_EXCL plus content verification,
// and directory restore uses Mkdir, so a concurrently published lock is never
// clobbered. On any failure the displaced lock is left in trash and the caller
// fails closed.
func restoreDisplacedLock(path, trash string) error {
	if lerr := os.Link(trash, path); lerr == nil {
		_ = os.Remove(trash)
		return nil
	}
	info, ierr := os.Lstat(trash)
	if ierr != nil {
		return fmt.Errorf("stale lock %s restore failed: %w", path, ierr)
	}
	if info.IsDir() {
		entries, derr := os.ReadDir(trash)
		if derr != nil {
			return fmt.Errorf("stale lock %s restore directory unreadable: %w", path, derr)
		}
		if len(entries) != 0 {
			return fmt.Errorf("stale lock %s reclaim displaced a non-empty directory", path)
		}
		if merr := os.Mkdir(path, info.Mode().Perm()); merr != nil {
			return fmt.Errorf("stale lock %s restore failed: %w", path, merr)
		}
		if rerr := os.Remove(trash); rerr != nil {
			return fmt.Errorf("stale lock %s restore cleanup failed: %w", path, rerr)
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("stale lock %s restore failed: displaced path is not a regular file or directory", path)
	}
	data, rerr := os.ReadFile(trash)
	if rerr != nil {
		return fmt.Errorf("stale lock %s restore read failed: %w", path, rerr)
	}
	if err := restoreDisplacedFile(path, data, info.Mode()); err != nil {
		return err
	}
	_ = os.Remove(trash)
	return nil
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
	var corruptKey string
	var corruptDeadline time.Time
	var corruptSince time.Time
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
				now := lockNow()
				if age := now.Sub(info.ModTime()); age > -corruptLockGrace && age < corruptLockGrace {
					key := string(before) + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10) + "\x00" + strconv.FormatInt(info.Size(), 10)
					if corruptSince.IsZero() {
						corruptSince = now
					}
					if now.Sub(corruptSince) >= time.Duration(corruptLockMaxGraceWindows)*corruptLockGrace {
						return nil, fmt.Errorf("already running: lock %s keeps being replaced while waiting for grace", path)
					}
					if key != corruptKey {
						corruptKey = key
						corruptDeadline = now.Add(corruptLockGrace)
					}
					if now.Before(corruptDeadline) {
						wait := corruptLockPoll
						if rem := corruptDeadline.Sub(now); rem < wait {
							wait = rem
						}
						if wait > 0 {
							lockSleep(wait)
						}
						attempt--
						continue
					}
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
		// Residual: without an OS-level lock, a third acquirer can publish in the
		// rename/restore gap and force fail-closed restore (ADR-048); no verified
		// lock is ever overwritten and this caller never believes it owns the lock.
		trash := fmt.Sprintf("%s.stale-%d-%d", path, me, lockNow().UnixNano())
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
	trash := fmt.Sprintf("%s.release-%d-%d", l.path, l.pid, lockNow().UnixNano())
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
