package config_test

import (
	"math"
	"testing"

	"buddy/internal/config"
)

func TestDefaultIsValid(t *testing.T) {
	if err := config.Default().Validate(); err != nil {
		t.Fatalf("default config must be valid: %v", err)
	}
}

func TestValidateRejectsIncoherentConfig(t *testing.T) {
	bad := []struct {
		name string
		mut  func(*config.Config)
	}{
		{"min>max", func(c *config.Config) { c.NoticeThrMin, c.NoticeThrMax = 0.9, 0.2 }},
		{"thr out of bounds", func(c *config.Config) { c.NoticeThr = 2 }},
		{"negative tune_lr", func(c *config.Config) { c.TuneLR = -0.1 }},
		{"NaN tune_lr", func(c *config.Config) { c.TuneLR = math.NaN() }},
		{"Inf rate", func(c *config.Config) { c.EnergyRate = math.Inf(1) }},
		{"negative window", func(c *config.Config) { c.TuneWindowS = -1 }},
		{"band inverted", func(c *config.Config) { c.TuneLowPerH, c.TuneHighPerH = 50, 10 }},
		{"zero timescale", func(c *config.Config) { c.TimeScale = 0 }},
		{"negative rate", func(c *config.Config) { c.CuriosityRate = -1 }},
		{"negative weight", func(c *config.Config) { c.WMismatch = -0.1 }},
		{"sleep threshold > 1", func(c *config.Config) { c.EnergySleepAt = 1.5 }},
		{"wake above sleep", func(c *config.Config) { c.WakeThreshold, c.EnergySleepAt = 0.9, 0.8 }},
		{"idle min > max", func(c *config.Config) { c.IdleAfterMinS, c.IdleAfterMaxS = 300, 100 }},
		{"zero max sleep", func(c *config.Config) { c.MaxSleepS = 0 }},
		{"zero effects per min", func(c *config.Config) { c.EffectsPerMin = 0 }},
		{"zero per scan", func(c *config.Config) { c.FilesPerScan = 0 }},
		{"zero seen cap", func(c *config.Config) { c.SeenLRUCap = 0 }},
		{"zero degrade recover", func(c *config.Config) { c.DegradeRecoverTicks = 0 }},
		{"negative parse_ms", func(c *config.Config) { c.ParseMs = -1 }},
		{"oversized parse_ms", func(c *config.Config) { c.ParseMs = 60001 }},
		{"zero tick cap", func(c *config.Config) { c.TickCapPerSec = 0 }},
		{"negative seed notes", func(c *config.Config) { c.SeedNotes = -1 }},
		{"oversized max line len", func(c *config.Config) { c.MaxLineLen = (1 << 20) + 1 }},
		{"negative zero dream cadence", func(c *config.Config) { c.DreamEveryS = math.Copysign(0, -1) }},
		{"notice min negative", func(c *config.Config) { c.NoticeThrMin = -0.1 }},
		{"notice max > 1", func(c *config.Config) { c.NoticeThrMax, c.NoticeThr = 1.2, 0.5 }},
		{"NaN energy rate", func(c *config.Config) { c.EnergyRate = math.NaN() }},
		{"Inf time scale", func(c *config.Config) { c.TimeScale = math.Inf(1) }},
		{"negative zero rate", func(c *config.Config) { c.EnergyRate = math.Copysign(0, -1) }},
		{"negative max log bytes", func(c *config.Config) { c.MaxLogBytes = -1 }},
		{"negative snapshot records", func(c *config.Config) { c.SnapshotRecords = -1 }},
		{"negative archive keep", func(c *config.Config) { c.ArchiveKeep = -1 }},
		{"negative dream cadence", func(c *config.Config) { c.DreamEveryS = -0.5 }},
		{"NaN dream cadence", func(c *config.Config) { c.DreamEveryS = math.NaN() }},
		{"idle span overflow", func(c *config.Config) { c.IdleAfterMinS, c.IdleAfterMaxS = 1, int64(math.MaxUint32)+2 }},
		{"negative max line len", func(c *config.Config) { c.MaxLineLen = -1 }},
	}
	for _, b := range bad {
		t.Run(b.name, func(t *testing.T) {
			c := config.Default()
			b.mut(&c)
			if err := c.Validate(); err == nil {
				t.Fatalf("expected Validate to reject %s", b.name)
			}
		})
	}
}

func TestHashValidatesConfig(t *testing.T) {
	valid := config.Default()
	if h, err := valid.Hash(); err != nil || len(h) != 64 {
		t.Fatalf("default Hash = %q, %v", h, err)
	}
	invalid := config.Default()
	invalid.TuneLR = math.NaN()
	if _, err := invalid.Hash(); err == nil {
		t.Fatal("Hash must reject an invalid config")
	}
	negZero := config.Default()
	negZero.DreamEveryS = math.Copysign(0, -1)
	if _, err := negZero.Hash(); err == nil {
		t.Fatal("Hash must reject negative zero")
	}
}
