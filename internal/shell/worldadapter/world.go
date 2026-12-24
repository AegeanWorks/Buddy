package worldadapter

import (
	"context"
	"fmt"
	"sync"

	"buddy/internal/config"
	"buddy/internal/core"
)

// Adapter is one closed external-world protocol. The registry maps the
// config.WorldAdapter name to a constructor. Implementations own all I/O for
// their protocol; core only sees validated events and closed EffectRequested
// values.
type Adapter interface {
	Name() string
	// EnsureLayout creates the adapter's confined directories under the world
	// (a no-op for purely remote adapters).
	EnsureLayout() error
	// Sense returns validated events (Perceived for tasks, WorldResult for
	// results, or Halted for unsafe/capped/unusable input).
	Sense() []core.Event
	// ValidateRequest rejects any request the adapter does not serve.
	ValidateRequest(req core.EffectRequested) error
	// RenderRequest renders the closed outbound request body.
	RenderRequest(req core.EffectRequested, from, ts string) (string, error)
	// StateDirs returns world-relative directory parts owned by this adapter.
	// init --force archives them transactionally (unless -keep-world) so a fresh
	// organism cannot fold or re-notice old adapter world state.
	StateDirs() [][]string
}

// FileAdapter is an adapter whose request artifacts are confined files written
// under the world (workspace adapter).
type FileAdapter interface {
	Adapter
	// EffectType is the closed effect type served by this adapter.
	EffectType() string
	// TargetDir returns the confined directory parts for request artifacts.
	TargetDir() []string
	// ArtifactSuffix is the file extension for request artifacts.
	ArtifactSuffix() string
	// ArtifactDirs returns all confined directories boot reconciliation may
	// verify and stale-temp sweep.
	ArtifactDirs() [][]string
}

// ExecResult is the closed outcome of one remote adapter effect execution.
// Reason must be a bounded programmatic token (never a URL, token, or body).
type ExecResult struct {
	OK       bool
	Denied   bool
	Canceled bool
	Path     string
	Hash     string
	Reason   string
}

// RemoteAdapter is an adapter whose effects are executed over a remote protocol
// (HTTP adapter) instead of being written as local files. Its effects are
// asynchronous so network I/O never blocks a tick.
type RemoteAdapter interface {
	Adapter
	// EffectType is the closed effect type served by this adapter.
	EffectType() string
	// PlannedPath returns the synthetic, secret-free plan path for an effect id.
	PlannedPath(id string) string
	// ExecuteEffect performs the planned request under ctx and returns a closed
	// result. It must never guess success: transport/status/schema failures are
	// OK=false with a programmatic reason.
	ExecuteEffect(ctx context.Context, req core.EffectRequested, plan core.EffectPlanned, body string) ExecResult
}

// ArtifactReconciler lets a remote adapter classify its synthetic planned paths
// during boot orphan reconciliation. handled=false falls back to the built-in
// file confinement checks.
type ArtifactReconciler interface {
	ArtifactCheck(path, contentHash string) (matched, denied, handled bool)
}

// Factory constructs a stateful adapter instance for one organism runner.
type Factory func(world string, cfg config.Config) (Adapter, error)

var (
	regMu    sync.RWMutex
	registry = map[string]Factory{}
)

// Register adds an adapter factory under its config name. It is intended for
// package init; duplicate/empty registrations panic because they are
// programming errors.
func Register(name string, f Factory) {
	if name == "" || f == nil {
		panic("world: invalid adapter registration")
	}
	regMu.Lock()
	defer regMu.Unlock()
	if _, exists := registry[name]; exists {
		panic("world: duplicate adapter registration " + name)
	}
	registry[name] = f
}

// Known reports whether name is a registered adapter.
func Known(name string) bool {
	regMu.RLock()
	_, ok := registry[name]
	regMu.RUnlock()
	return ok
}

// ForConfig returns the adapter selected by cfg.WorldAdapter. An empty name
// returns (nil, nil): the adapter is disabled. Unknown names return an error
// (config.Validate already rejects them before hashing).
func ForConfig(cfg config.Config, world string) (Adapter, error) {
	if cfg.WorldAdapter == "" {
		return nil, nil
	}
	regMu.RLock()
	f := registry[cfg.WorldAdapter]
	regMu.RUnlock()
	if f == nil {
		return nil, fmt.Errorf("world adapter %q is not registered", cfg.WorldAdapter)
	}
	return f(world, cfg)
}

// ArtifactDirsFor returns the confined artifact directories for the adapter
// selected by cfg (nil when disabled/unknown or purely remote). It does not
// touch the filesystem and is used to wire boot reconciliation and stale-temp
// sweeps.
func ArtifactDirsFor(cfg config.Config) [][]string {
	a, err := ForConfig(cfg, "")
	if err != nil || a == nil {
		return nil
	}
	fa, ok := a.(FileAdapter)
	if !ok {
		return nil
	}
	return fa.ArtifactDirs()
}

// StateDirsFor returns the configured adapter's world-relative state dirs
// (nil when disabled/unknown). It does not touch the filesystem.
func StateDirsFor(cfg config.Config) [][]string {
	a, err := ForConfig(cfg, "")
	if err != nil || a == nil {
		return nil
	}
	return a.StateDirs()
}

// AllStateDirs returns the union of every registered adapter's state dirs so
// init --force can archive old adapter state even when the new config selects
// a different adapter (or the old config is unreadable).
func AllStateDirs() [][]string {
	regMu.RLock()
	factories := make([]Factory, 0, len(registry))
	for _, f := range registry {
		factories = append(factories, f)
	}
	regMu.RUnlock()
	seen := map[string]bool{}
	var out [][]string
	for _, f := range factories {
		a, err := f("", config.Config{})
		if err != nil || a == nil {
			continue
		}
		for _, parts := range a.StateDirs() {
			key := ""
			for _, p := range parts {
				key += "/" + p
			}
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, parts)
		}
	}
	return out
}

// EnsureLayoutFor creates the configured adapter's world directories at init.
func EnsureLayoutFor(cfg config.Config, world string) error {
	a, err := ForConfig(cfg, world)
	if err != nil || a == nil {
		return err
	}
	return a.EnsureLayout()
}
