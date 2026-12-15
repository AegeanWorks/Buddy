// Package effect interprets closed EffectRequested values. v1 has exactly one:
// write-journal. It is idempotent (filename derived from the effect ID, atomic
// same-bytes write) and confined to world/journal/.
package effect

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"buddy/internal/core"
)

type Effector struct {
	world string
}

func New(world string) *Effector { return &Effector{world: world} }

type Result struct {
	OK     bool
	Path   string
	Hash   string
	Reason string
}

var idRe = regexp.MustCompile(`^e-[0-9a-f]{16}$`)

// checkRequest validates the closed request at the sink as well (defence in depth):
// only the allowlisted type and a server-generated hex ID are accepted, so a
// crafted ID cannot influence the filename or path.
func checkRequest(req core.EffectRequested) error {
	if req.Type != "write-journal" {
		return fmt.Errorf("effect type %q not allowlisted", req.Type)
	}
	if !idRe.MatchString(req.ID) {
		return fmt.Errorf("invalid effect id %q", req.ID)
	}
	return nil
}

// journalDir resolves world/journal and refuses it if it is not a real directory
// confined under the world (a junction/symlink could redirect writes outside).
func (e *Effector) journalDir() (string, error) {
	dir := filepath.Join(e.world, "journal")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	li, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
		return "", fmt.Errorf("journal dir %s is not a plain directory", dir)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(e.world))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("journal dir escapes world: %s", resolved)
	}
	return dir, nil
}

// Plan resolves and logs the target for an EffectRequested (shell-owned path),
// confining it to world/journal/. Returns the planned path and content hash.
func (e *Effector) Plan(req core.EffectRequested, body string) (core.EffectPlanned, error) {
	if err := checkRequest(req); err != nil {
		return core.EffectPlanned{}, err
	}
	dir, err := e.journalDir()
	if err != nil {
		return core.EffectPlanned{}, err
	}
	name := req.ID + ".md"
	path := filepath.Join(dir, name)
	if rel, err := filepath.Rel(dir, filepath.Clean(path)); err != nil || rel == ".." || strings.ContainsAny(rel, `/\`) {
		return core.EffectPlanned{}, fmt.Errorf("journal path escapes sandbox: %s", path)
	}
	sum := sha256.Sum256([]byte(body))
	return core.EffectPlanned{ID: req.ID, Type: req.Type, Path: path, ContentHash: hex.EncodeToString(sum[:])}, nil
}

// Run writes the planned journal atomically. Idempotent: if the file already
// exists with the expected content hash, it is treated as success. The temp file
// is fsynced before the rename so a crash cannot leave an empty/partial journal.
func (e *Effector) Run(req core.EffectRequested, plan core.EffectPlanned, body string) Result {
	if err := checkRequest(req); err != nil {
		return Result{OK: false, Path: plan.Path, Reason: err.Error()}
	}
	dir, err := e.journalDir()
	if err != nil {
		return Result{OK: false, Path: plan.Path, Reason: err.Error()}
	}
	if rel, err := filepath.Rel(dir, filepath.Clean(plan.Path)); err != nil || rel == ".." || strings.ContainsAny(rel, `/\`) {
		return Result{OK: false, Path: plan.Path, Reason: "plan path outside journal dir"}
	}
	if existing, err := os.ReadFile(plan.Path); err == nil {
		sum := sha256.Sum256(existing)
		if hex.EncodeToString(sum[:]) == plan.ContentHash {
			return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
		}
	}
	tmp := plan.Path + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Result{OK: false, Path: plan.Path, Reason: "open-tmp: " + err.Error()}
	}
	if _, err := f.WriteString(body); err == nil {
		err = f.Sync()
	}
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmp)
		return Result{OK: false, Path: plan.Path, Reason: "write-tmp: " + err.Error()}
	}
	if err := os.Rename(tmp, plan.Path); err != nil {
		_ = os.Remove(tmp)
		return Result{OK: false, Path: plan.Path, Reason: "rename: " + err.Error()}
	}
	return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
}
