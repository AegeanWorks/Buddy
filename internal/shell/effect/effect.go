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

// Plan resolves and logs the target for an EffectRequested (shell-owned path),
// confining it to world/journal/. Returns the planned path and content hash.
func (e *Effector) Plan(req core.EffectRequested, body string) (core.EffectPlanned, error) {
	dir := filepath.Join(e.world, "journal")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return core.EffectPlanned{}, err
	}
	name := req.ID + ".md"
	path := filepath.Join(dir, name)
	// Confinement check.
	if rel, err := filepath.Rel(dir, filepath.Clean(path)); err != nil || rel == ".." || len(rel) > 0 && rel[0] == '.' {
		return core.EffectPlanned{}, fmt.Errorf("journal path escapes sandbox: %s", path)
	}
	sum := sha256.Sum256([]byte(body))
	return core.EffectPlanned{ID: req.ID, Type: req.Type, Path: path, ContentHash: hex.EncodeToString(sum[:])}, nil
}

// Run writes the planned journal atomically. Idempotent: if the file already
// exists with the expected content hash, it is treated as success.
func (e *Effector) Run(req core.EffectRequested, plan core.EffectPlanned, body string) Result {
	if existing, err := os.ReadFile(plan.Path); err == nil {
		sum := sha256.Sum256(existing)
		if hex.EncodeToString(sum[:]) == plan.ContentHash {
			return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
		}
	}
	tmp := plan.Path + fmt.Sprintf(".tmp-%d", time.Now().UnixNano())
	if err := os.WriteFile(tmp, []byte(body), 0o644); err != nil {
		return Result{OK: false, Path: plan.Path, Reason: "write-tmp: " + err.Error()}
	}
	if err := os.Rename(tmp, plan.Path); err != nil {
		_ = os.Remove(tmp)
		return Result{OK: false, Path: plan.Path, Reason: "rename: " + err.Error()}
	}
	return Result{OK: true, Path: plan.Path, Hash: plan.ContentHash}
}
