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
