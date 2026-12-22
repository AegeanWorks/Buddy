package worldadapter

import (
	"fmt"
	"sync"

	"buddy/internal/config"
	"buddy/internal/core"
)

// Adapter is one closed external-world protocol. The registry maps the
// config.WorldAdapter name to a constructor; the workspace adapter is the only
// implementation shipped today (future HTTP/API adapters plug in here without
// changing core). Implementations own all I/O for their protocol; core only
// sees validated events and closed EffectRequested values.
type Adapter interface {
	Name() string
	EffectType() string
	// EnsureLayout creates the adapter's confined directories under the world.
	EnsureLayout() error
	// Sense scans inbound channels and returns validated events (Perceived for
	// tasks, WorldResult for results, or Halted for unsafe/capped input).
	Sense() []core.Event
	// TargetDir returns the confined directory parts for request artifacts.
	TargetDir() []string
	// ArtifactSuffix is the file extension for request artifacts.
	ArtifactSuffix() string
	// ValidateRequest rejects any request the adapter does not serve.
	ValidateRequest(req core.EffectRequested) error
	// RenderRequest renders the closed outbound request body.
	RenderRequest(req core.EffectRequested, from, ts string) (string, error)
	// ArtifactDirs returns all confined directories boot reconciliation may
	// verify and stale-temp sweep.
	ArtifactDirs() [][]string
}

// Factory constructs a stateful adapter instance for one organism runner.
type Factory func(world string, cfg config.Config) (Adapter, error)

var (
	regMu    sync.RWMutex
	registry = map[string]Factory{}
)

// Register adds an adapter factory under its config name. It is intended for
// package init (the workspace adapter registers itself); duplicate/empty
// registrations panic because they are programming errors.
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
// selected by cfg (nil when disabled/unknown). It does not touch the filesystem
// and is used to wire boot reconciliation and stale-temp sweeps.
func ArtifactDirsFor(cfg config.Config) [][]string {
	if cfg.WorldAdapter == "" {
		return nil
	}
	regMu.RLock()
	f := registry[cfg.WorldAdapter]
	regMu.RUnlock()
	if f == nil {
		return nil
	}
	a, err := f("", cfg)
	if err != nil || a == nil {
		return nil
	}
	return a.ArtifactDirs()
}

// EnsureLayoutFor creates the configured adapter's world directories at init.
func EnsureLayoutFor(cfg config.Config, world string) error {
	a, err := ForConfig(cfg, world)
	if err != nil || a == nil {
		return err
	}
	return a.EnsureLayout()
}
