package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
)

type Config struct {
	TimeScale float64 `json:"time_scale"`

	WMismatch float64 `json:"w_mismatch"`
	WNovelty  float64 `json:"w_novelty"`
	NoticeThr float64 `json:"notice_thr"`

	EnergyRate           float64 `json:"energy_rate"`
	CuriosityRate        float64 `json:"curiosity_rate"`
	CuriosityDecayPerMin float64 `json:"curiosity_decay_per_min"`
	CuriosityIdleAfterS  float64 `json:"curiosity_idle_after_s"`
	AsleepRestorePerSec  float64 `json:"asleep_restore_per_sec"`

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
	TickCapPerSec   int   `json:"tick_cap_per_sec"`
	MaxLogBytes     int64 `json:"max_log_bytes"`

	DtCapNs   int64 `json:"dt_cap_ns"`
	SeedNotes int   `json:"seed_notes"`

	// Self-tuning (P8: operator-set bounds the organism cannot widen).
	NoticeThrMin float64 `json:"notice_thr_min"`
	NoticeThrMax float64 `json:"notice_thr_max"`
	TuneLR       float64 `json:"tune_lr"`
	TuneWindowS  float64 `json:"tune_window_s"`
	TuneLowPerH  float64 `json:"tune_low_per_h"`
	TuneHighPerH float64 `json:"tune_high_per_h"`
}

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
		DtCapNs:              30 * 60 * 1e9,
		SeedNotes:            3,

		NoticeThrMin: 0.2,
		NoticeThrMax: 0.9,
		TuneLR:       0.05,
		TuneWindowS:  600,
		TuneLowPerH:  12,
		TuneHighPerH: 55,
	}
}

func (c Config) Hash() (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
