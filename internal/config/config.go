package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
)

type Config struct {
	TimeScale float64 `json:"time_scale"`

	WMismatch float64 `json:"w_mismatch"`
	WNovelty  float64 `json:"w_novelty"`
	NoticeThr float64 `json:"notice_thr"`

	EnergyRate    float64 `json:"energy_rate"`
	CuriosityRate float64 `json:"curiosity_rate"`

	// Reserved (inert) knobs from the removed idle-decay model: the reducer now
	// uses rise-and-satisfy only (see core/reduce.go). Kept, validated and hashed
	// so existing organisms' Genesis ConfigHash stays stable; they do not affect
	// behavior.
	CuriosityDecayPerMin float64 `json:"curiosity_decay_per_min"`
	CuriosityIdleAfterS  float64 `json:"curiosity_idle_after_s"`

	AsleepRestorePerSec float64 `json:"asleep_restore_per_sec"`

	WakeThreshold float64 `json:"wake_threshold"`
	EnergySleepAt float64 `json:"energy_sleep_at"`

	IdleAfterMinS int64 `json:"idle_after_min_s"`
	IdleAfterMaxS int64 `json:"idle_after_max_s"`

	MaxSleepS  int64 `json:"max_sleep_s"`
	SeenLRUCap int   `json:"seen_lru_cap"`

	MaxBytesPerFile int64 `json:"max_bytes_per_file"`
	FilesPerScan    int   `json:"files_per_scan"`
	MaxLineLen      int   `json:"max_line_len"`
	ParseMs         int   `json:"parse_ms"`
	EffectsPerMin   int   `json:"effects_per_min"`
	TickCapPerSec   int   `json:"tick_cap_per_sec"` // max processed ticks/s; clamps the run cadence
	MaxLogBytes     int64 `json:"max_log_bytes"`
	// SnapshotRecords is the active-segment record count at which the runner
	// archives the segment, writes a snapshot, and starts a fresh active log.
	// 0 disables rotation (the log cap then halts as before).
	SnapshotRecords int `json:"snapshot_records"`
	// ArchiveKeep bounds retained archive segments after rotation: >0 keeps the
	// newest N (older ones are pruned after the snapshot is durable); 0 keeps all.
	ArchiveKeep int `json:"archive_keep"`
	// DreamEveryS is the asleep-seconds cadence for deterministic dream
	// consolidation events (C-tier dreaming); 0 disables dreaming.
	DreamEveryS float64 `json:"dream_every_s"`

	DtCapNs int64 `json:"dt_cap_ns"`
	// SeedNotes is the number of first-run notes init writes into world/notes/
	// (never world/inbox/, so they do not fire back-to-back notices).
	SeedNotes int `json:"seed_notes"`

	// Self-tuning (P8: operator-set bounds the organism cannot widen).
	NoticeThrMin float64 `json:"notice_thr_min"`
	NoticeThrMax float64 `json:"notice_thr_max"`
	TuneLR       float64 `json:"tune_lr"`
	TuneWindowS  float64 `json:"tune_window_s"`
	TuneLowPerH  float64 `json:"tune_low_per_h"`
	TuneHighPerH float64 `json:"tune_high_per_h"`

	// Degradation ladder: consecutive healthy ticks needed to drop a level.
	DegradeRecoverTicks int `json:"degrade_recover_ticks"`

	// Optional advisory LLM think organ (future LLM slice). All fields use
	// omitempty and zero defaults so the LLM-disabled default ConfigHash stays
	// byte-identical to previous organisms.
	LLMEnabled     bool    `json:"llm_enabled,omitempty"`
	LLMThinkEveryS float64 `json:"llm_think_every_s,omitempty"` // awake seconds between requests
	LLMTimeoutMs   int     `json:"llm_timeout_ms,omitempty"`
	LLMAllowRemote bool    `json:"llm_allow_remote,omitempty"`
	// LLMActionLoop lets persisted ThinkCompleted advice choose among the closed
	// action set on a later quiet awake Tick (ADR-059). Requires LLMEnabled;
	// false keeps the think organ strictly advisory. omitempty preserves the
	// default ConfigHash.
	LLMActionLoop bool `json:"llm_action_loop,omitempty"`

	// Optional minimal deterministic habitat world (two places, hunger,
	// forage/eat loop). omitempty retains the default ConfigHash when disabled.
	HabitatEnabled bool `json:"habitat_enabled,omitempty"`

	// Optional external world adapter. "" disables it (omitempty retains the
	// default ConfigHash); "workspace" enables the confined file-backed
	// workspace protocol under world/workspace/; "http" enables the remote
	// HTTP world protocol (endpoint/token come from BUDDY_WORLD_HTTP_URL and
	// BUDDY_WORLD_HTTP_TOKEN, never from config).
	WorldAdapter string `json:"world_adapter,omitempty"`
	// WorldAllowRemote permits a non-loopback HTTPS endpoint for the http world
	// adapter (loopback HTTP is the default). Only valid with world_adapter=http.
	WorldAllowRemote bool `json:"world_allow_remote,omitempty"`
	// WorldTimeoutMs bounds each http world adapter request; 0 uses the default.
	WorldTimeoutMs int `json:"world_timeout_ms,omitempty"`
}

const (
	DefaultLLMThinkEveryS = 300.0
	DefaultLLMTimeoutMs   = 15000
	minLLMThinkEveryS     = 10.0
	maxLLMThinkEveryS     = 86400.0
	minLLMTimeoutMs       = 100
	maxLLMTimeoutMs       = 60000
	// WorldAdapterWorkspace selects the confined file-backed workspace
	// adapter (world/workspace/{inbox,requests,results,quarantine}).
	WorldAdapterWorkspace = "workspace"
	// WorldAdapterHTTP selects the remote HTTP world protocol.
	WorldAdapterHTTP      = "http"
	DefaultWorldTimeoutMs = 5000
	minWorldTimeoutMs     = 100
	maxWorldTimeoutMs     = 60000
)

func Default() Config {
	return Config{
		TimeScale:            10,
		WMismatch:            0.5,
		WNovelty:             0.5,
		NoticeThr:            0.5,
		EnergyRate:           1.0 / 1800,
		CuriosityRate:        1.0 / 3600,
		CuriosityDecayPerMin: 0.05,
		CuriosityIdleAfterS:  300,
		AsleepRestorePerSec:  1.0 / 60,
		WakeThreshold:        0.2,
		EnergySleepAt:        0.8,
		IdleAfterMinS:        150,
		IdleAfterMaxS:        220,
		MaxSleepS:            1200,
		SeenLRUCap:           256,
		MaxBytesPerFile:      1 << 20,
		FilesPerScan:         100,
		MaxLineLen:           4096,
		ParseMs:              50,
		EffectsPerMin:        30,
		TickCapPerSec:        2,
		MaxLogBytes:          64 << 20,
		SnapshotRecords:      200000,
		ArchiveKeep:          0,
		DreamEveryS:          2.0,
		DtCapNs:              30 * 60 * 1e9,
		SeedNotes:            3,

		NoticeThrMin: 0.2,
		NoticeThrMax: 0.9,
		TuneLR:       0.1,
		TuneWindowS:  600,
		TuneLowPerH:  12,
		TuneHighPerH: 60,

		DegradeRecoverTicks: 8,
	}
}

// Validate rejects a configuration the organism cannot safely run with. In
// particular the self-tuning bounds must be coherent: a negative TuneLR would
// invert the control loop, and NoticeThrMin > NoticeThrMax would clamp to noise.
func (c Config) Validate() error {
	finite := func(name string, v float64) error {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("%s must be finite, got %v", name, v)
		}
		if v == 0 && math.Signbit(v) {
			// -0.0 encodes as "-0" in JSON and would change the Genesis hash
			// relative to 0.0: reject it.
			return fmt.Errorf("%s must not be negative zero", name)
		}
		return nil
	}
	for _, p := range []struct {
		name string
		v    float64
	}{
		{"time_scale", c.TimeScale},
		{"notice_thr", c.NoticeThr}, {"notice_thr_min", c.NoticeThrMin}, {"notice_thr_max", c.NoticeThrMax},
		{"w_mismatch", c.WMismatch}, {"w_novelty", c.WNovelty}, {"energy_rate", c.EnergyRate},
		{"curiosity_rate", c.CuriosityRate}, {"curiosity_decay_per_min", c.CuriosityDecayPerMin},
		{"curiosity_idle_after_s", c.CuriosityIdleAfterS}, {"asleep_restore_per_sec", c.AsleepRestorePerSec},
		{"wake_threshold", c.WakeThreshold}, {"energy_sleep_at", c.EnergySleepAt},
		{"tune_lr", c.TuneLR}, {"tune_window_s", c.TuneWindowS}, {"tune_low_per_h", c.TuneLowPerH},
		{"tune_high_per_h", c.TuneHighPerH},
		{"dream_every_s", c.DreamEveryS},
		{"llm_think_every_s", c.LLMThinkEveryS},
	} {
		if err := finite(p.name, p.v); err != nil {
			return err
		}
	}
	if c.NoticeThrMin < 0 || c.NoticeThrMin > c.NoticeThrMax || c.NoticeThrMax > 1 {
		return fmt.Errorf("notice_thr bounds invalid: min=%v max=%v (need 0<=min<=max<=1)", c.NoticeThrMin, c.NoticeThrMax)
	}
	if c.NoticeThr < c.NoticeThrMin || c.NoticeThr > c.NoticeThrMax {
		return fmt.Errorf("notice_thr %v outside [%v,%v]", c.NoticeThr, c.NoticeThrMin, c.NoticeThrMax)
	}
	if c.TuneLR < 0 {
		return fmt.Errorf("tune_lr must be >= 0, got %v", c.TuneLR)
	}
	if c.TuneWindowS < 0 {
		return fmt.Errorf("tune_window_s must be >= 0 (0 disables), got %v", c.TuneWindowS)
	}
	if c.TuneLowPerH < 0 || c.TuneHighPerH < c.TuneLowPerH {
		return fmt.Errorf("tune tempo band invalid: low=%v high=%v", c.TuneLowPerH, c.TuneHighPerH)
	}
	if c.TimeScale <= 0 {
		return fmt.Errorf("time_scale must be > 0, got %v", c.TimeScale)
	}
	if c.EnergyRate < 0 || c.CuriosityRate < 0 || c.AsleepRestorePerSec < 0 {
		return fmt.Errorf("drive rates must be >= 0")
	}
	if c.FilesPerScan < 1 || c.MaxBytesPerFile < 1 || c.MaxLineLen < 0 || c.MaxLineLen > maxLineLenCap {
		return fmt.Errorf("perceive caps invalid: files_per_scan=%d (>=1) max_bytes_per_file=%d (>=1) max_line_len=%d (0=default 4096, max %d)",
			c.FilesPerScan, c.MaxBytesPerFile, c.MaxLineLen, maxLineLenCap)
	}
	if c.SeenLRUCap < 1 {
		return fmt.Errorf("seen_lru_cap must be >= 1, got %d", c.SeenLRUCap)
	}
	if c.DegradeRecoverTicks < 1 {
		return fmt.Errorf("degrade_recover_ticks must be >= 1, got %d", c.DegradeRecoverTicks)
	}
	if c.WMismatch < 0 || c.WNovelty < 0 {
		return fmt.Errorf("attention weights must be >= 0: w_mismatch=%v w_novelty=%v", c.WMismatch, c.WNovelty)
	}
	if c.WakeThreshold < 0 || c.WakeThreshold > 1 || c.EnergySleepAt < 0 || c.EnergySleepAt > 1 {
		return fmt.Errorf("energy bounds must be in [0,1]: wake_threshold=%v energy_sleep_at=%v", c.WakeThreshold, c.EnergySleepAt)
	}
	if c.WakeThreshold > c.EnergySleepAt {
		return fmt.Errorf("wake_threshold %v must be <= energy_sleep_at %v", c.WakeThreshold, c.EnergySleepAt)
	}
	if c.CuriosityDecayPerMin < 0 || c.CuriosityIdleAfterS < 0 {
		return fmt.Errorf("curiosity decay fields must be >= 0")
	}
	if c.IdleAfterMinS < 1 || c.IdleAfterMaxS < c.IdleAfterMinS {
		return fmt.Errorf("idle window invalid: min=%d max=%d (need 1<=min<=max)", c.IdleAfterMinS, c.IdleAfterMaxS)
	}
	if c.IdleAfterMaxS-c.IdleAfterMinS > int64(math.MaxUint32)-1 {
		return fmt.Errorf("idle window span too large: min=%d max=%d (span must fit uint32)", c.IdleAfterMinS, c.IdleAfterMaxS)
	}
	if c.MaxSleepS < 1 {
		return fmt.Errorf("max_sleep_s must be >= 1, got %d", c.MaxSleepS)
	}
	if c.MaxLogBytes < 0 || c.DtCapNs < 1 {
		return fmt.Errorf("max_log_bytes must be >= 0 (0 disables the cap) and dt_cap_ns must be >= 1")
	}
	if c.SnapshotRecords < 0 {
		return fmt.Errorf("snapshot_records must be >= 0 (0 disables rotation), got %d", c.SnapshotRecords)
	}
	if c.ArchiveKeep < 0 {
		return fmt.Errorf("archive_keep must be >= 0 (0 keeps all archives), got %d", c.ArchiveKeep)
	}
	if c.DreamEveryS < 0 {
		return fmt.Errorf("dream_every_s must be finite and >= 0 (0 disables), got %v", c.DreamEveryS)
	}
	if c.ParseMs < 0 || c.ParseMs > maxParseMs || c.EffectsPerMin < 1 || c.TickCapPerSec < 1 || c.SeedNotes < 0 {
		return fmt.Errorf("limits invalid: parse_ms=%d (0..%d) effects_per_min=%d tick_cap_per_sec=%d seed_notes=%d",
			c.ParseMs, maxParseMs, c.EffectsPerMin, c.TickCapPerSec, c.SeedNotes)
	}
	switch c.WorldAdapter {
	case "", WorldAdapterWorkspace, WorldAdapterHTTP:
	default:
		return fmt.Errorf("world_adapter %q is not supported (supported: %q, %q; empty disables)",
			c.WorldAdapter, WorldAdapterWorkspace, WorldAdapterHTTP)
	}
	if c.WorldAdapter != WorldAdapterHTTP {
		if c.WorldAllowRemote {
			return fmt.Errorf("world_allow_remote is only valid with world_adapter=%q", WorldAdapterHTTP)
		}
		if c.WorldTimeoutMs != 0 {
			return fmt.Errorf("world_timeout_ms is only valid with world_adapter=%q", WorldAdapterHTTP)
		}
	} else if c.WorldTimeoutMs != 0 && (c.WorldTimeoutMs < minWorldTimeoutMs || c.WorldTimeoutMs > maxWorldTimeoutMs) {
		return fmt.Errorf("world_timeout_ms must be 0 or in [%d,%d], got %d", minWorldTimeoutMs, maxWorldTimeoutMs, c.WorldTimeoutMs)
	}
	if !c.LLMEnabled {
		if c.LLMActionLoop {
			return fmt.Errorf("llm_action_loop requires llm_enabled=true")
		}
		if c.LLMThinkEveryS != 0 || c.LLMTimeoutMs != 0 || c.LLMAllowRemote {
			return fmt.Errorf("LLM fields must be zero/false when llm_enabled=false")
		}
		return nil
	}
	if c.LLMThinkEveryS < minLLMThinkEveryS || c.LLMThinkEveryS > maxLLMThinkEveryS {
		return fmt.Errorf("llm_think_every_s must be in [%g,%g] when llm_enabled=true, got %v",
			minLLMThinkEveryS, maxLLMThinkEveryS, c.LLMThinkEveryS)
	}
	if c.LLMTimeoutMs < minLLMTimeoutMs || c.LLMTimeoutMs > maxLLMTimeoutMs {
		return fmt.Errorf("llm_timeout_ms must be in [%d,%d] when llm_enabled=true, got %d",
			minLLMTimeoutMs, maxLLMTimeoutMs, c.LLMTimeoutMs)
	}
	return nil
}

// Upper bounds keep duration/int conversions overflow-safe and bound preview
// allocation (ParseMs is multiplied by time.Millisecond; MaxLineLen sizes previews).
const (
	maxParseMs    = 60_000
	maxLineLenCap = 1 << 20
)

func (c Config) Hash() (string, error) {
	if err := c.Validate(); err != nil {
		return "", err
	}
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
