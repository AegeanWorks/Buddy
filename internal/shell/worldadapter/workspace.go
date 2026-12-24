package worldadapter

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/nooverwrite"
)

const (
	workspaceDir  = "workspace"
	inboxDir      = "inbox"
	requestsDir   = "requests"
	resultsDir    = "results"
	quarantineDir = "quarantine"
	envelopeExt   = ".json"
)

type fileSig struct {
	size  int64
	mtime int64
}

type workspaceAdapter struct {
	world     string
	worldRoot string
	cfg       config.Config

	inboxSig    map[string]fileSig
	inboxHash   map[string]string
	inboxCursor string // last processed candidate name (stable under churn)

	resultSig    map[string]fileSig
	resultHash   map[string]string
	resultCursor string
}

func init() {
	Register(config.WorldAdapterWorkspace, func(world string, cfg config.Config) (Adapter, error) {
		return &workspaceAdapter{
			world:      world,
			cfg:        cfg,
			inboxSig:   map[string]fileSig{},
			inboxHash:  map[string]string{},
			resultSig:  map[string]fileSig{},
			resultHash: map[string]string{},
		}, nil
	})
}

func (a *workspaceAdapter) Name() string           { return config.WorldAdapterWorkspace }
func (a *workspaceAdapter) EffectType() string     { return core.WorldEffectRequest }
func (a *workspaceAdapter) TargetDir() []string    { return []string{workspaceDir, requestsDir} }
func (a *workspaceAdapter) ArtifactSuffix() string { return envelopeExt }
func (a *workspaceAdapter) ArtifactDirs() [][]string {
	return [][]string{{workspaceDir, requestsDir}}
}

// StateDirs returns the adapter-owned world directory archived by init --force.
func (a *workspaceAdapter) StateDirs() [][]string {
	return [][]string{{workspaceDir}}
}

var (
	_ Adapter     = (*workspaceAdapter)(nil)
	_ FileAdapter = (*workspaceAdapter)(nil)
)

// ValidateRequest enforces the closed world-request shape before the effect
// sink plans or writes an artifact: addressed task hash only, inline trusted
// delivery, no recipient/body fields derived from untrusted input.
func (a *workspaceAdapter) ValidateRequest(req core.EffectRequested) error {
	if req.Type != core.WorldEffectRequest {
		return fmt.Errorf("effect type %q is not a workspace request", req.Type)
	}
	if req.Delivery != core.DeliveryInlineTrusted {
		return fmt.Errorf("delivery class %d not permitted for %s", req.Delivery, core.WorldEffectRequest)
	}
	if req.To != "" {
		return fmt.Errorf("%s must not carry a message target", core.WorldEffectRequest)
	}
	if !core.ValidEffectID(req.ID) {
		return fmt.Errorf("invalid effect id %q", req.ID)
	}
	if !core.ValidTaskHash(req.TaskHash) {
		return fmt.Errorf("invalid task hash %q", req.TaskHash)
	}
	return nil
}

func (a *workspaceAdapter) RenderRequest(req core.EffectRequested, from, ts string) (string, error) {
	if err := a.ValidateRequest(req); err != nil {
		return "", err
	}
	return RenderRequest(req, from, ts)
}

// EnsureLayout creates world/workspace/{inbox,results,requests,quarantine}
// with per-component confinement checks (no link/junction may redirect any
// step). Missing directories are created; existing escapes fail closed.
func (a *workspaceAdapter) EnsureLayout() error {
	if a.world == "" {
		return fmt.Errorf("workspace adapter: world directory is empty")
	}
	for _, parts := range [][]string{
		{workspaceDir, inboxDir},
		{workspaceDir, resultsDir},
		{workspaceDir, requestsDir},
		{workspaceDir, quarantineDir},
	} {
		if _, err := confinedMkdir(a.world, parts...); err != nil {
			return fmt.Errorf("create workspace layout: %w", err)
		}
	}
	return nil
}

// Sense scans the workspace inbox (tasks) and results channel. Any unsafe
// listing (missing channel, link/junction escape, hard link, symlink) or capped
// input (oversize, parse error/budget) fails closed with Halted{HaltPerceive} or
// Halted{HaltCaps}; capped input is quarantined first when confinement allows.
func (a *workspaceAdapter) Sense() []core.Event {
	if a.cfg.FilesPerScan < 1 || a.world == "" {
		return nil
	}
	root, ok := a.resolveRoot()
	if !ok {
		return []core.Event{core.Halted{Reason: core.HaltPerceive}}
	}
	taskEvs, halt := a.scanChannel(root, &a.inboxSig, &a.inboxHash, &a.inboxCursor, "task", workspaceDir, inboxDir)
	if halt != nil {
		return []core.Event{*halt}
	}
	resultEvs, halt := a.scanChannel(root, &a.resultSig, &a.resultHash, &a.resultCursor, "result", workspaceDir, resultsDir)
	if halt != nil {
		return []core.Event{*halt}
	}
	out := make([]core.Event, 0, len(taskEvs)+len(resultEvs))
	out = append(out, taskEvs...)
	out = append(out, resultEvs...)
	return out
}

func (a *workspaceAdapter) resolveRoot() (string, bool) {
	if a.world == "" {
		return "", false
	}
	if a.worldRoot == "" {
		r, err := filepath.EvalSymlinks(a.world)
		if err != nil {
			return "", false
		}
		a.worldRoot = r
	}
	return a.worldRoot, true
}

func (a *workspaceAdapter) scanChannel(root string, sigs *map[string]fileSig, hashes *map[string]string, cursor *string, kind string, parts ...string) ([]core.Event, *core.Halted) {
	dir := filepath.Join(append([]string{a.world}, parts...)...)
	li, err := os.Lstat(dir)
	if err != nil || li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
		return nil, &core.Halted{Reason: core.HaltPerceive}
	}
	channel, err := filepath.EvalSymlinks(dir)
	if err != nil || !underRoot(root, channel) {
		return nil, &core.Halted{Reason: core.HaltPerceive}
	}
	entries, err := os.ReadDir(channel)
	if err != nil {
		return nil, &core.Halted{Reason: core.HaltPerceive}
	}
	limit := a.cfg.MaxBytesPerFile
	if limit <= 0 || limit > MaxEnvelopeBytes {
		limit = MaxEnvelopeBytes
	}
	var out []core.Event
	// Only protocol envelopes (.json non-directory entries) are scan candidates;
	// temp/non-protocol files (workers write *.tmp then rename) are ignored and
	// must not consume the FilesPerScan budget, or churn in temp files could
	// starve real tasks.
	cands := make([]os.DirEntry, 0, len(entries))
	current := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), envelopeExt) {
			continue
		}
		cands = append(cands, e)
		current[e.Name()] = true
	}
	examined := 0
	capped := false
	nFiles := len(cands)
	start := 0
	if nFiles > a.cfg.FilesPerScan && *cursor != "" {
		// Cursors are candidate names (os.ReadDir order is filename-sorted), so
		// adding/removing files between scans cannot make the cursor point at a
		// different envelope and starve a task; if the last processed file is
		// gone the rotation restarts from the first candidate.
		for i, e := range cands {
			if e.Name() == *cursor {
				start = (i + 1) % nFiles
				break
			}
		}
	}
	rawReached := 0
	for k := 0; k < nFiles; k++ {
		if examined >= a.cfg.FilesPerScan {
			capped = true
			break
		}
		e := cands[(start+k)%nFiles]
		examined++
		rawReached = k + 1
		name := e.Name()
		info, ierr := e.Info()
		if ierr != nil {
			delete(*sigs, name)
			delete(*hashes, name)
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return nil, &core.Halted{Reason: core.HaltPerceive}
		}
		if info.Size() > limit {
			full, ok, unsafe := confineEntry(root, channel, name)
			if unsafe {
				return nil, &core.Halted{Reason: core.HaltPerceive}
			}
			if ok && a.quarantine(root, full, name) {
				delete(*sigs, name)
				delete(*hashes, name)
			}
			return nil, &core.Halted{Reason: core.HaltCaps}
		}
		sig := fileSig{size: info.Size(), mtime: info.ModTime().UnixNano()}
		if prev, ok := (*sigs)[name]; ok && prev == sig {
			continue
		}
		full, ok, unsafe := confineEntry(root, channel, name)
		if unsafe {
			return nil, &core.Halted{Reason: core.HaltPerceive}
		}
		if !ok {
			delete(*sigs, name)
			delete(*hashes, name)
			continue
		}
		f, oerr := os.Open(full)
		if oerr != nil {
			delete(*sigs, name)
			delete(*hashes, name)
			continue
		}
		post, serr := f.Stat()
		if serr != nil || !post.Mode().IsRegular() || !os.SameFile(info, post) || post.Size() != info.Size() {
			_ = f.Close()
			delete(*sigs, name)
			delete(*hashes, name)
			continue
		}
		if hasMultipleLinksFile(f) {
			// Inspect the open handle's link count (no path re-resolution): a
			// hard-linked envelope fails closed, never skipped.
			_ = f.Close()
			return nil, &core.Halted{Reason: core.HaltPerceive}
		}
		data, rerr := io.ReadAll(io.LimitReader(f, limit+1))
		_ = f.Close()
		if rerr != nil {
			delete(*sigs, name)
			delete(*hashes, name)
			continue
		}
		if int64(len(data)) > limit {
			if a.quarantine(root, full, name) {
				delete(*sigs, name)
				delete(*hashes, name)
			}
			return nil, &core.Halted{Reason: core.HaltCaps}
		}
		sum := sha256.Sum256(data)
		h := hex.EncodeToString(sum[:])
		(*sigs)[name] = sig
		if (*hashes)[name] == h {
			continue // metadata changed, content identical
		}
		// Parse budget bounds the envelope parser itself (the file read is
		// already hard-capped); it must not count confinement/IO time, which can
		// spike on a loaded host and would spuriously quarantine valid input.
		parseStart := time.Now()
		var ev core.Event
		switch kind {
		case "task":
			if _, perr := ParseTask(data); perr != nil {
				return nil, a.rejectEnvelope(root, full, name, sigs, hashes)
			}
			ev = core.Perceived{Source: core.WorldSourceWorkspace, Hash: h, Size: int64(len(data)), IsNovel: true}
		default:
			res, perr := ParseResult(data)
			if perr != nil {
				return nil, a.rejectEnvelope(root, full, name, sigs, hashes)
			}
			ev = res
		}
		if budget := time.Duration(a.cfg.ParseMs) * time.Millisecond; budget > 0 && time.Since(parseStart) > budget {
			if a.quarantine(root, full, name) {
				delete(*sigs, name)
				delete(*hashes, name)
			}
			return nil, &core.Halted{Reason: core.HaltCaps}
		}
		(*hashes)[name] = h
		out = append(out, ev)
	}
	if capped && rawReached > 0 {
		*cursor = cands[(start+rawReached-1)%nFiles].Name()
	} else {
		*cursor = ""
	}
	for name := range *sigs {
		if !current[name] {
			delete(*sigs, name)
			delete(*hashes, name)
		}
	}
	return out, nil
}

// rejectEnvelope quarantines a malformed workspace envelope when confinement
// allows and returns the parse-caps halt. The halt is emitted even when the
// move fails (fail closed; the file is retried next scan).
func (a *workspaceAdapter) rejectEnvelope(root, full, name string, sigs *map[string]fileSig, hashes *map[string]string) *core.Halted {
	delete(*sigs, name)
	delete(*hashes, name)
	_ = a.quarantine(root, full, name)
	return &core.Halted{Reason: core.HaltCaps}
}

// confineEntry resolves a direct child of a resolved channel directory and
// refuses symlinks, non-regular files, hard links and any path that resolves
// outside the pinned world root. transient=false, unsafe=true means a
// confinement violation (fail closed); transient unavailable entries are ok=false
// with unsafe=false so the scan can retry next tick.
func confineEntry(root, channel, name string) (path string, ok bool, unsafe bool) {
	if strings.ContainsAny(name, `/\`) {
		return "", false, true
	}
	full := filepath.Join(channel, name)
	li, err := os.Lstat(full)
	if err != nil {
		return "", false, false
	}
	if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() {
		return "", false, true
	}
	if hasMultipleLinksPath(full) {
		// Hard link or uninspectable link count: fail closed (an unverifiable
		// count must not let a hard-linked envelope be skipped indefinitely).
		return "", false, true
	}
	resolved, err := filepath.EvalSymlinks(full)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, false
		}
		return "", false, true
	}
	if !underRoot(root, resolved) || !underRoot(channel, resolved) {
		return "", false, true
	}
	return resolved, true, false
}

// quarantine moves an already-confined envelope into workspace/quarantine with
// no-clobber semantics, re-checking confinement on the quarantine directory and
// the source identity before moving.
func (a *workspaceAdapter) quarantine(root, src, name string) bool {
	if a.world == "" || !underRoot(root, src) {
		return false
	}
	qdir, err := confinedMkdir(a.world, workspaceDir, quarantineDir)
	if err != nil {
		return false
	}
	info, err := os.Lstat(src)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return false
	}
	if hasMultipleLinksPath(src) {
		return false
	}
	moved := false
	for i := 0; i < 1000 && !moved; i++ {
		cand := filepath.Join(qdir, name)
		if i > 0 {
			cand = filepath.Join(qdir, fmt.Sprintf("%s.%d", name, i))
		}
		if _, lerr := os.Lstat(cand); lerr == nil {
			continue
		} else if !os.IsNotExist(lerr) {
			return false
		}
		cur, cerr := os.Lstat(src)
		if cerr != nil || cur.Mode()&os.ModeSymlink != 0 || !cur.Mode().IsRegular() || !os.SameFile(info, cur) {
			return false
		}
		if hasMultipleLinksPath(src) {
			return false
		}
		if merr := nooverwrite.Move(src, cand); merr == nil {
			post, perr := os.Lstat(cand)
			if perr != nil || post.Mode()&os.ModeSymlink != 0 || !post.Mode().IsRegular() || !os.SameFile(info, post) {
				_ = os.Remove(cand)
				return false
			}
			if hasMultipleLinksPath(cand) {
				_ = os.Remove(cand)
				return false
			}
			moved = true
			break
		} else if errors.Is(merr, os.ErrExist) || os.IsExist(merr) {
			continue
		}
		return false
	}
	if !moved {
		return false
	}
	if d, derr := os.Open(qdir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return true
}

// underRoot reports whether target resolves inside root (not equal, not ..).
func underRoot(root, target string) bool {
	if root == "" || target == "" {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(target))
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

// confinedMkdir creates and verifies root/parts... component by component:
// each component must be a real directory (no symlink/junction) that resolves
// under the resolved root. Returns the resolved leaf directory.
func confinedMkdir(root string, parts ...string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("empty root")
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	rroot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	cur := rroot
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return "", fmt.Errorf("invalid path component %q", part)
		}
		next := filepath.Join(cur, part)
		if err := os.Mkdir(next, 0o755); err != nil && !os.IsExist(err) {
			return "", err
		}
		li, lerr := os.Lstat(next)
		if lerr != nil {
			return "", lerr
		}
		if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
			return "", fmt.Errorf("not a real directory: %s", next)
		}
		resolved, rerr := filepath.EvalSymlinks(next)
		if rerr != nil {
			return "", rerr
		}
		if !underRoot(rroot, resolved) {
			return "", fmt.Errorf("directory escapes world: %s", next)
		}
		cur = resolved
	}
	return cur, nil
}
