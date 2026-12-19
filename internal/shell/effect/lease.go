package effect

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const leaseDirName = "leases"

type leaseRecord struct {
	ID        string `json:"id"`
	PID       int    `json:"pid"`
	ExpiresMs int64  `json:"expires_ms"`
}

// LeaseDir returns the reserve-lease directory inside the state directory.
func LeaseDir(stateDir string) string { return filepath.Join(stateDir, leaseDirName) }

// safeLeaseDir resolves state/leases under the resolved state dir, refusing a
// linked/junctioned or non-directory lease root. Missing dirs are returned under
// the resolved state root (create=true creates them and re-validates).
func safeLeaseDir(stateDir string, create bool) (string, error) {
	root, err := filepath.EvalSymlinks(filepath.Clean(stateDir))
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, leaseDirName)
	li, err := os.Lstat(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", err
		}
		if !create {
			return dir, nil
		}
		if mkErr := os.Mkdir(dir, 0o700); mkErr != nil {
			return "", mkErr
		}
		li, err = os.Lstat(dir)
		if err != nil {
			return "", err
		}
	}
	if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
		return "", deny(fmt.Sprintf("lease dir %s is not a plain directory", dir))
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", deny(fmt.Sprintf("lease dir escapes state dir: %s", resolved))
	}
	return resolved, nil
}

func leaseFileName(id string) (string, error) {
	if !idRe.MatchString(id) {
		return "", deny(fmt.Sprintf("invalid lease effect id %q", id))
	}
	return id + ".lease", nil
}

// ReserveLease atomically creates a reserve lease for an async effect before it
// starts (O_EXCL under state/leases/<id>.lease). A pre-existing lease is an
// error: double execution is refused; boot reconciliation clears stale leases
// held by a crashed owner after the state-dir lock is taken.
func ReserveLease(stateDir, id string, now time.Time, ttl time.Duration) error {
	name, err := leaseFileName(id)
	if err != nil {
		return err
	}
	dir, err := safeLeaseDir(stateDir, true)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	if ttl <= 0 {
		ttl = time.Minute
	}
	if li, lerr := os.Lstat(path); lerr == nil {
		if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() || hasMultipleLinks(path) {
			return deny(fmt.Sprintf("lease %s is not a plain file", path))
		}
		return fmt.Errorf("effect lease already held for %s", id)
	} else if !os.IsNotExist(lerr) {
		return lerr
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		if os.IsExist(err) {
			return fmt.Errorf("effect lease already held for %s", id)
		}
		return err
	}
	b, merr := json.Marshal(leaseRecord{ID: id, PID: os.Getpid(), ExpiresMs: now.Add(ttl).UnixMilli()})
	if merr == nil {
		_, merr = f.Write(b)
	}
	if merr == nil {
		merr = f.Sync()
	}
	cerr := f.Close()
	if merr == nil {
		merr = cerr
	}
	if merr != nil {
		_ = os.Remove(path)
		return merr
	}
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// ReleaseLease removes an effect's reserve lease (best effort idempotent).
func ReleaseLease(stateDir, id string) error {
	name, err := leaseFileName(id)
	if err != nil {
		return err
	}
	dir, derr := safeLeaseDir(stateDir, false)
	if derr != nil {
		return derr
	}
	if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// LeaseExists reports whether a reserve lease file is present for the effect id.
func LeaseExists(stateDir, id string) bool {
	name, err := leaseFileName(id)
	if err != nil {
		return false
	}
	dir, derr := safeLeaseDir(stateDir, false)
	if derr != nil {
		return false
	}
	path := filepath.Join(dir, name)
	li, err := os.Lstat(path)
	return err == nil && li.Mode()&os.ModeSymlink == 0 && li.Mode().IsRegular() && !hasMultipleLinks(path)
}

// LeaseIDs returns the sorted effect ids with a plain lease file present.
// Used at boot so a started/leased effect whose EffectPlanned record is missing
// is still surfaced as unknown instead of being silently dropped.
func LeaseIDs(stateDir string) ([]string, error) {
	dir, derr := safeLeaseDir(stateDir, false)
	if derr != nil {
		if os.IsNotExist(derr) {
			return nil, nil
		}
		return nil, derr
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".lease") {
			continue
		}
		id := strings.TrimSuffix(e.Name(), ".lease")
		if _, ierr := leaseFileName(id); ierr != nil {
			continue
		}
		full := filepath.Join(dir, e.Name())
		li, lerr := os.Lstat(full)
		if lerr != nil || li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() || hasMultipleLinks(full) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids, nil
}

// ClearLeases removes every reserve lease in the state directory. Boot calls it
// after reconciliation while holding the state-dir lock, so any remaining lease
// belongs to a crashed owner and is stale.
func ClearLeases(stateDir string) error {
	dir, derr := safeLeaseDir(stateDir, false)
	if derr != nil {
		if os.IsNotExist(derr) {
			return nil
		}
		return derr
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".lease") {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
