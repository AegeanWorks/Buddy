// Package effect interprets closed EffectRequested values. The allowlist is
// local, sandboxed effects:
//   - write-journal: idempotent world/journal/<id>.md (noticed/self journals)
//   - write-message: idempotent world/social/outbox/<id>.json (templated peer reply)
//   - world-request: idempotent adapter-owned request artifact (only when the
//     configured world adapter serves the type)
//
// All are idempotent (filename derived from the effect ID, atomic same-bytes
// write) and confined under the world; egress delivery is rejected.
package effect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"buddy/internal/core"
	"buddy/internal/shell/nooverwrite"
	worldpkg "buddy/internal/shell/worldadapter"
)

type Effector struct {
	world   string
	adapter worldpkg.Adapter
}

func New(world string) *Effector { return &Effector{world: world} }

// NewWithAdapter enables the adapter's closed effect type (e.g. world-request)
// in addition to the built-in journal/message effects. A nil adapter keeps the
// default allowlist unchanged.
func NewWithAdapter(world string, adapter worldpkg.Adapter) *Effector {
	return &Effector{world: world, adapter: adapter}
}

type Result struct {
	OK       bool
	Denied   bool // policy/confinement denial rather than an I/O failure
	Canceled bool // aborted before commit because its context was canceled
	Path     string
	Hash     string
	Reason   string
}

var idRe = regexp.MustCompile(`^e-[0-9a-f]{16}$`)

var tempArtifactRe = regexp.MustCompile(`^e-[0-9a-f]{16}\.(md|json)\.tmp-[0-9]+$`)

// SweepStaleTemps removes leftover uncommitted effect temp files from journal
// and social outbox directories. Files must match the exact effect temp naming
// pattern and be plain single-link files in a confined directory; best effort.
func SweepStaleTemps(world string) int { return SweepStaleTempsFor(world, nil) }

// SweepStaleTempsFor also sweeps adapter artifact directories (confined like
// the built-in dirs). Extra dirs are typically world.ArtifactDirsFor(cfg).
func SweepStaleTempsFor(world string, extraDirs [][]string) int {
	e := New(world)
	cleaned := 0
	dirs := make([][]string, 0, 2+len(extraDirs))
	dirs = append(dirs, []string{"journal"}, []string{"social", "outbox"})
	dirs = append(dirs, extraDirs...)
	for _, parts := range dirs {
		dir, ok := e.existingSafeDir(parts...)
		if !ok {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		removed := false
		for _, entry := range entries {
			if entry.IsDir() || !tempArtifactRe.MatchString(entry.Name()) {
				continue
			}
			full := filepath.Join(dir, entry.Name())
			li, err := os.Lstat(full)
			if err != nil || li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() || hasMultipleLinks(full) {
				continue
			}
			if os.Remove(full) == nil {
				cleaned++
				removed = true
			}
		}
		if removed {
			if d, err := os.Open(dir); err == nil {
				_ = d.Sync()
				_ = d.Close()
			}
		}
	}
	return cleaned
}

func (e *Effector) existingSafeDir(parts ...string) (string, bool) {
	root, err := filepath.EvalSymlinks(filepath.Clean(e.world))
	if err != nil {
		return "", false
	}
	cur := root
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", false
		}
		next := filepath.Join(cur, part)
		li, err := os.Lstat(next)
		if err != nil || li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
			return "", false
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", false
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return "", false
		}
		cur = resolved
	}
	return cur, true
}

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
// only the allowlisted types and a server-generated hex ID are accepted, so a
// crafted ID cannot influence the filename or path. write-message additionally
// requires a valid peer target (it flows into the rendered envelope only).
// Adapter effect types are accepted only when the configured adapter serves
// that exact type and validates the request itself.
func (e *Effector) adapterEffectType() string {
	if e.adapter == nil {
		return ""
	}
	if fa, ok := e.adapter.(worldpkg.FileAdapter); ok {
		return fa.EffectType()
	}
	if ra, ok := e.adapter.(worldpkg.RemoteAdapter); ok {
		return ra.EffectType()
	}
	return ""
}

func (e *Effector) checkRequest(req core.EffectRequested) error {
	if req.Type == core.WorldEffectRequest {
		if e.adapter == nil || e.adapterEffectType() != req.Type {
			return deny(fmt.Sprintf("effect type %q not allowlisted", req.Type))
		}
		if err := e.adapter.ValidateRequest(req); err != nil {
			return deny(err.Error())
		}
		return nil
	}
	switch req.Type {
	case "write-journal":
		if req.To != "" {
			return deny("write-journal must not carry a message target")
		}
		switch req.Delivery {
		case core.DeliveryInlineTrusted, core.DeliveryAsync:
		default:
			return deny(fmt.Sprintf("delivery class %d not permitted for write-journal", req.Delivery))
		}
	case "write-message":
		if !core.ValidPeerID(req.To) {
			return deny(fmt.Sprintf("invalid message target %q", req.To))
		}
		if req.Delivery != core.DeliveryInlineTrusted {
			return deny(fmt.Sprintf("delivery class %d not permitted for write-message", req.Delivery))
		}
	default:
		return deny(fmt.Sprintf("effect type %q not allowlisted", req.Type))
	}
	if !idRe.MatchString(req.ID) {
		return deny(fmt.Sprintf("invalid effect id %q", req.ID))
	}
	return nil
}

// safeDir resolves a confined directory under the world, creating missing path
// components one at a time and refusing any link/junction escape at every step.
// Returns the RESOLVED directory so later joins/writes use the path actually
// validated, not a lexical path that could be swapped to a link.
func (e *Effector) safeDir(parts ...string) (string, error) {
	cleanWorld := filepath.Clean(e.world)
	if _, err := os.Lstat(cleanWorld); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if mkErr := os.MkdirAll(cleanWorld, 0o700); mkErr != nil {
			return "", mkErr
		}
	}
	root, err := filepath.EvalSymlinks(cleanWorld)
	if err != nil {
		return "", err
	}
	cur := root
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", deny(fmt.Sprintf("invalid directory component %q", part))
		}
		next := filepath.Join(cur, part)
		if _, err := os.Lstat(next); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			if mkErr := os.Mkdir(next, 0o700); mkErr != nil {
				return "", mkErr
			}
			if pd, perr := os.Open(cur); perr == nil {
				_ = pd.Sync()
				_ = pd.Close()
			}
		}
		li, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
			return "", deny(fmt.Sprintf("directory %s is not a plain directory", next))
		}
		resolved, err := filepath.EvalSymlinks(next)
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return "", deny(fmt.Sprintf("directory escapes world: %s", resolved))
		}
		cur = resolved
	}
	return cur, nil
}

// target resolves the confined directory and filename for an effect request.
func (e *Effector) target(req core.EffectRequested) (dir, name string, err error) {
	if err := e.checkRequest(req); err != nil {
		return "", "", err
	}
	if req.Type == core.WorldEffectRequest {
		fa, ok := e.adapter.(worldpkg.FileAdapter)
		if !ok {
			return "", "", deny("world adapter does not serve file artifacts")
		}
		dir, err = e.safeDir(fa.TargetDir()...)
		name = req.ID + fa.ArtifactSuffix()
		if err != nil {
			return "", "", err
		}
		return dir, name, nil
	}
	switch req.Type {
	case "write-message":
		dir, err = e.safeDir("social", "outbox")
		name = req.ID + ".json"
	default:
		dir, err = e.safeDir("journal")
		name = req.ID + ".md"
	}
	if err != nil {
		return "", "", err
	}
	return dir, name, nil
}

// Plan resolves and logs the target for an EffectRequested (shell-owned path),
// confining it under the effect's world directory. Returns the planned path,
// content hash, and target metadata carried for crash recovery.
func (e *Effector) Plan(req core.EffectRequested, body string) (core.EffectPlanned, error) {
	if err := e.checkRequest(req); err != nil {
		return core.EffectPlanned{}, err
	}
	if req.Type == core.WorldEffectRequest {
		if ra, ok := e.adapter.(worldpkg.RemoteAdapter); ok {
			if _, isFile := e.adapter.(worldpkg.FileAdapter); !isFile {
				path := ra.PlannedPath(req.ID)
				if path == "" {
					return core.EffectPlanned{}, deny("remote adapter returned an empty plan path")
				}
				sum := sha256.Sum256([]byte(body))
				return core.EffectPlanned{
					ID:          req.ID,
					Type:        req.Type,
					Path:        path,
					ContentHash: hex.EncodeToString(sum[:]),
					To:          req.To,
					TaskHash:    req.TaskHash,
				}, nil
			}
		}
	}
	dir, name, err := e.target(req)
	if err != nil {
		return core.EffectPlanned{}, err
	}
	path := filepath.Join(dir, name)
	if rel, err := filepath.Rel(dir, filepath.Clean(path)); err != nil || rel == ".." || strings.ContainsAny(rel, `/\`) {
		return core.EffectPlanned{}, deny(fmt.Sprintf("effect path escapes sandbox: %s", path))
	}
	sum := sha256.Sum256([]byte(body))
	return core.EffectPlanned{
		ID:          req.ID,
		Type:        req.Type,
		Path:        path,
		ContentHash: hex.EncodeToString(sum[:]),
		To:          req.To,
		TaskHash:    req.TaskHash,
	}, nil
}

// Run writes the planned artifact atomically. Idempotent: if the file already
// exists with the expected content hash, it is treated as success. The temp file
// is fsynced before the rename so a crash cannot leave an empty/partial artifact.
func (e *Effector) Run(req core.EffectRequested, plan core.EffectPlanned, body string) Result {
	return e.RunContext(context.Background(), req, plan, body)
}

// runRemote validates a remote adapter plan against the request/body and
// delegates execution to the adapter. The synthetic plan path is cross-checked
// so a tampered log plan cannot redirect or fake an effect.
func (e *Effector) runRemote(ctx context.Context, ra worldpkg.RemoteAdapter, req core.EffectRequested, plan core.EffectPlanned, body string) Result {
	bodySum := sha256.Sum256([]byte(body))
	wantHash := hex.EncodeToString(bodySum[:])
	if plan.ID != req.ID || plan.Type != req.Type || plan.To != req.To || plan.TaskHash != req.TaskHash ||
		plan.Path != ra.PlannedPath(req.ID) {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan does not match request"}
	}
	if plan.ContentHash != wantHash {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan content hash does not match body"}
	}
	out := ra.ExecuteEffect(ctx, req, plan, body)
	res := Result{OK: out.OK, Denied: out.Denied, Canceled: out.Canceled, Path: plan.Path, Hash: out.Hash, Reason: out.Reason}
	if res.OK && res.Hash == "" {
		res.Hash = plan.ContentHash
	}
	return res
}

// RunContext is Run with cancellation checks before doing work and immediately
// before the atomic commit. A canceled run never commits and reports Canceled.
func (e *Effector) RunContext(ctx context.Context, req core.EffectRequested, plan core.EffectPlanned, body string) Result {
	if err := e.checkRequest(req); err != nil {
		return Result{OK: false, Denied: true, Path: plan.Path, Reason: err.Error()}
	}
	if err := ctx.Err(); err != nil {
		return Result{OK: false, Canceled: true, Path: plan.Path, Reason: "canceled"}
	}
	if req.Type == core.WorldEffectRequest {
		if ra, ok := e.adapter.(worldpkg.RemoteAdapter); ok {
			if _, isFile := e.adapter.(worldpkg.FileAdapter); !isFile {
				return e.runRemote(ctx, ra, req, plan, body)
			}
		}
	}
	dir, name, err := e.target(req)
	if err != nil {
		return Result{OK: false, Denied: IsDenied(err), Path: plan.Path, Reason: err.Error()}
	}
	if rel, err := filepath.Rel(dir, filepath.Clean(plan.Path)); err != nil || rel == ".." || strings.ContainsAny(rel, `/\`) {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan path outside effect dir"}
	}
	// Cross-validate the plan against the request and body: a tampered plan (e.g.
	// decoded from the log at boot) must not point at another effect's file or
	// fake idempotency with a foreign hash.
	bodySum := sha256.Sum256([]byte(body))
	wantHash := hex.EncodeToString(bodySum[:])
	if plan.ID != req.ID || plan.Type != req.Type || plan.To != req.To || plan.TaskHash != req.TaskHash || filepath.Clean(plan.Path) != filepath.Join(dir, name) {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan does not match request"}
	}
	if plan.ContentHash != wantHash {
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "plan content hash does not match body"}
	}
	// Inspect the leaf before reading: os.ReadFile follows symlinks, so a planted
	// link at the artifact path must not be trusted as the existing artifact.
	if fl, lerr := os.Lstat(plan.Path); lerr == nil {
		if fl.Mode()&os.ModeSymlink != 0 || !fl.Mode().IsRegular() || hasMultipleLinks(plan.Path) {
			return Result{OK: false, Path: plan.Path, Denied: true, Reason: "effect path is a link, not a plain file"}
		}
		// Open, then re-validate the opened descriptor against the Lstat snapshot so
		// a name swap to a symlink/other file in the gap cannot be read; compare only
		// bytes of the expected body length (never slurp an attacker-sized file).
		f, oerr := os.Open(plan.Path)
		if oerr != nil {
			return Result{OK: false, Path: plan.Path, Reason: "open existing: " + oerr.Error()}
		}
		post, serr := f.Stat()
		if serr != nil {
			_ = f.Close()
			return Result{OK: false, Path: plan.Path, Reason: "stat existing: " + serr.Error()}
		}
		if !post.Mode().IsRegular() || !os.SameFile(fl, post) || post.Size() != int64(len(body)) {
			_ = f.Close()
			return Result{OK: false, Path: plan.Path, Denied: true, Reason: "effect conflict: existing content differs"}
		}
		h := sha256.New()
		_, herr := io.Copy(h, f)
		cerr := f.Close()
		if herr == nil {
			herr = cerr
		}
		if herr != nil {
			return Result{OK: false, Path: plan.Path, Reason: "read existing: " + herr.Error()}
		}
		if hex.EncodeToString(h.Sum(nil)) == plan.ContentHash {
			return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
		}
		// Existing content differs: never silently overwrite another artifact.
		return Result{OK: false, Path: plan.Path, Denied: true, Reason: "effect conflict: existing content differs"}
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
	if ctx.Err() != nil {
		_ = os.Remove(tmp)
		return Result{OK: false, Canceled: true, Path: plan.Path, Reason: "canceled"}
	}
	// Commit without clobber: atomic no-replace move (hard link primary; OS
	// no-replace rename fallback where hard links are unsupported).
	if err := nooverwrite.Move(tmp, plan.Path); err != nil {
		_ = os.Remove(tmp)
		if errors.Is(err, os.ErrExist) || os.IsExist(err) {
			return Result{OK: false, Path: plan.Path, Denied: true, Reason: "effect conflict: target appeared"}
		}
		return Result{OK: false, Path: plan.Path, Reason: "commit: " + err.Error()}
	}
	// Sync the directory so the rename itself is durable (best effort: Windows
	// does not support directory handles the same way).
	if d, derr := os.Open(dir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
}
