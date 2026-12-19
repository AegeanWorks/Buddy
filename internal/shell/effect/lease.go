package effect

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

func leasePath(stateDir, id string) (string, error) {
	if !idRe.MatchString(id) {
		return "", deny(fmt.Sprintf("invalid lease effect id %q", id))
	}
	return filepath.Join(LeaseDir(stateDir), id+".lease"), nil
}

// ReserveLease atomically creates a reserve lease for an async effect before it
// starts (O_EXCL under state/leases/<id>.lease). A pre-existing lease is an
// error: double execution is refused; boot reconciliation clears stale leases
// held by a crashed owner after the state-dir lock is taken.
func ReserveLease(stateDir, id string, now time.Time, ttl time.Duration) error {
	path, err := leasePath(stateDir, id)
	if err != nil {
		return err
	}
	dir := LeaseDir(stateDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if ttl <= 0 {
		ttl = time.Minute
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
	path, err := leasePath(stateDir, id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// LeaseExists reports whether a reserve lease file is present for the effect id.
func LeaseExists(stateDir, id string) bool {
	path, err := leasePath(stateDir, id)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

// ClearLeases removes every reserve lease in the state directory. Boot calls it
// after reconciliation while holding the state-dir lock, so any remaining lease
// belongs to a crashed owner and is stale.
func ClearLeases(stateDir string) error {
	entries, err := os.ReadDir(LeaseDir(stateDir))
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
		if err := os.Remove(filepath.Join(LeaseDir(stateDir), e.Name())); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}
