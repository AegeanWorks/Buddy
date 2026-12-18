// Package effect interprets closed EffectRequested values. v1 has exactly one:
// write-journal. It is idempotent (filename derived from the effect ID, atomic
// same-bytes write) and confined to world/journal/.
package effect

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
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
	Denied bool // policy/confinement denial rather than an I/O failure
	Path   string
	Hash   string
	Reason string
}

var idRe = regexp.MustCompile(`^e-[0-9a-f]{16}$`)

// deniedError marks a policy/confinement denial (as opposed to raw OS I/O).
type deniedError struct{ msg string }

func (e *deniedError) Error() string { return e.msg }

func deny(msg string) error { return &deniedError{msg: msg} }

// IsDenied reports whether err is a policy/confinement denial rather than an I/O
// failure (the runner maps denials to HaltVeto and I/O failures to HaltAppend).
func IsDenied(err error) bool {
	var d *deniedError
	return errors.As(err, &d)
}

// checkRequest validates the closed request at the sink as well (defence in depth):
// only the allowlisted type and a server-generated hex ID are accepted, so a
// crafted ID cannot influence the filename or path.
func checkRequest(req core.EffectRequested) error {
	if req.Type != "write-journal" {
		return deny(fmt.Sprintf("effect type %q not allowlisted", req.Type))
	}
	if !idRe.MatchString(req.ID) {
		return deny(fmt.Sprintf("invalid effect id %q", req.ID))
	}
	return nil
}

// journalDir resolves world/journal and refuses it if it is not a real directory
// confined under the world (a junction/symlink could redirect writes outside).
func (e *Effector) journalDir() (string, error) {
	dir := filepath.Join(e.world, "journal")
	// Lstat first: never create anything if the path already exists (it may be a
	// symlink/junction that must be rejected, not followed).
	if _, err := os.Lstat(dir); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
		// Make the new directory entry durable (best effort).
		if pd, perr := os.Open(filepath.Dir(dir)); perr == nil {
			_ = pd.Sync()
			_ = pd.Close()
		}
	}
	li, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
		return "", deny(fmt.Sprintf("journal dir %s is not a plain directory", dir))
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
		return "", deny(fmt.Sprintf("journal dir escapes world: %s", resolved))
	}
	// Return the RESOLVED directory so later joins/writes use the path that was
	// actually validated, not a lexical path that could be swapped to a link.
	return resolved, nil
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
		return core.EffectPlanned{}, deny(fmt.Sprintf("journal path escapes sandbox: %s", path))
	}
	sum := sha256.Sum256([]byte(body))
	return core.EffectPlanned{ID: req.ID, Type: req.Type, Path: path, ContentHash: hex.EncodeToString(sum[:])}, nil
}

// Run writes the planned journal atomically. Idempotent: if the file already
// exists with the expected content hash, it is treated as success. The temp file
// is fsynced before the rename so a crash cannot leave an empty/partial journal.
func (e *Effector) Run(req core.EffectRequested, plan core.EffectPlanned, body string) Result {
	if err := checkRequest(req); err != nil {
		return Result{OK: false, Denied: true, Path: plan.Path, Reason: err.Error()}
	}
	dir, err := e.journalDir()
	if err != nil {
		return Result{OK: false, Denied: IsDenied(err), Path: plan.Path, Reason: err.Error()}
	}
	if rel, err := filepath.Rel(dir, filepath.Clean(plan.Path)); err != nil || rel == ".." || strings.ContainsAny(rel, `/\`) {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan path outside journal dir"}
	}
	// Cross-validate the plan against the request and body: a tampered plan (e.g.
	// decoded from the log at boot) must not point at another effect's file or
	// fake idempotency with a foreign hash.
	wantName := req.ID + ".md"
	bodySum := sha256.Sum256([]byte(body))
	wantHash := hex.EncodeToString(bodySum[:])
	if plan.ID != req.ID || plan.Type != req.Type || filepath.Clean(plan.Path) != filepath.Join(dir, wantName) {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan does not match request"}
	}
	if plan.ContentHash != wantHash {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan content hash does not match body"}
	}
	// Inspect the leaf before reading: os.ReadFile follows symlinks, so a planted
	// link at world/journal/<id>.md must not be trusted as the existing journal.
	if fl, lerr := os.Lstat(plan.Path); lerr == nil {
		if fl.Mode()&os.ModeSymlink != 0 || !fl.Mode().IsRegular() || hasMultipleLinks(plan.Path) {
			return Result{OK: false, Path: plan.Path, Denied: true, Reason: "journal path is a link, not a plain file"}
		}
		existing, rerr := os.ReadFile(plan.Path)
		if rerr != nil {
			return Result{OK: false, Path: plan.Path, Reason: "read existing: " + rerr.Error()}
		}
		sum := sha256.Sum256(existing)
		if hex.EncodeToString(sum[:]) == plan.ContentHash {
			return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
		}
		// Existing content differs: never silently overwrite another journal.
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "journal conflict: existing content differs"}
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return Result{OK: false, Path: plan.Path, Reason: "stat existing: " + lerr.Error()}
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
	// Sync the directory so the rename itself is durable (best effort: Windows
	// does not support directory handles the same way).
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
}
