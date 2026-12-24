package config_test

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"buddy/internal/config"
)

func TestDefaultIsValid(t *testing.T) {
	if err := config.Default().Validate(); err != nil {
		t.Fatalf("default config must be valid: %v", err)
	}
}

func TestDefaultHashStable(t *testing.T) {
	// Pre-LLM-fields default hash; omitempty keeps the default JSON byte-identical.
	const want = "c13745fb45f5735512ffce24d7e43b2f9d89c0fce91b41fb94c6712383368723"
	got, err := config.Default().Hash()
	if err != nil {
		t.Fatalf("default Hash: %v", err)
	}
	if got != want {
		t.Fatalf("default config hash changed: got %s want %s", got, want)
	}
}

func TestEnabledLLMConfigValid(t *testing.T) {
	c := config.Default()
	c.LLMEnabled = true
	c.LLMThinkEveryS = config.DefaultLLMThinkEveryS
	c.LLMTimeoutMs = config.DefaultLLMTimeoutMs
	c.LLMAllowRemote = true
	if err := c.Validate(); err != nil {
		t.Fatalf("enabled LLM config should be valid: %v", err)
	}
	h, err := c.Hash()
	if err != nil || len(h) != 64 {
		t.Fatalf("enabled LLM Hash = %q, %v", h, err)
	}
	if h == "c13745fb45f5735512ffce24d7e43b2f9d89c0fce91b41fb94c6712383368723" {
		t.Fatal("enabled LLM config must have a distinct hash")
	}
}

func TestHTTPWorldAdapterConfigValidationAndHash(t *testing.T) {
	c := config.Default()
	c.WorldAdapter = config.WorldAdapterHTTP
	if err := c.Validate(); err != nil {
		t.Fatalf("http adapter config should be valid: %v", err)
	}
	h, err := c.Hash()
	if err != nil || len(h) != 64 {
		t.Fatalf("http adapter Hash = %q, %v", h, err)
	}
	dh, _ := config.Default().Hash()
	wh := c
	wh.WorldAdapter = config.WorldAdapterWorkspace
	whHash, _ := wh.Hash()
	if h == dh || h == whHash {
		t.Fatal("http adapter hash must differ from default and workspace")
	}
	defJSON, _ := json.Marshal(config.Default())
	if strings.Contains(string(defJSON), "world_adapter") || strings.Contains(string(defJSON), "world_allow_remote") || strings.Contains(string(defJSON), "world_timeout_ms") {
		t.Fatalf("default config must omit world adapter fields: %s", defJSON)
	}

	remote := c
	remote.WorldAllowRemote = true
	remote.WorldTimeoutMs = 3000
	if err := remote.Validate(); err != nil {
		t.Fatalf("http allow_remote+timeout should be valid: %v", err)
	}
	rh, _ := remote.Hash()
	if rh == h {
		t.Fatal("allow_remote/timeout must change the hash")
	}
	b, _ := json.Marshal(remote)
	if !strings.Contains(string(b), `"world_allow_remote":true`) || !strings.Contains(string(b), `"world_timeout_ms":3000`) {
		t.Fatalf("http adapter fields did not serialize: %s", b)
	}

	bad := []func(*config.Config){
		func(x *config.Config) { x.WorldAdapter = config.WorldAdapterWorkspace; x.WorldAllowRemote = true },
		func(x *config.Config) { x.WorldAdapter = config.WorldAdapterWorkspace; x.WorldTimeoutMs = 1000 },
		func(x *config.Config) { x.WorldAdapter = ""; x.WorldAllowRemote = true },
		func(x *config.Config) { x.WorldAdapter = ""; x.WorldTimeoutMs = 1000 },
		func(x *config.Config) { x.WorldTimeoutMs = 50 },
		func(x *config.Config) { x.WorldTimeoutMs = 60001 },
		func(x *config.Config) { x.WorldTimeoutMs = -1 },
		func(x *config.Config) { x.WorldAdapter = "HTTP" },
	}
	for i, mut := range bad {
		x := c
		mut(&x)
		if err := x.Validate(); err == nil {
			t.Fatalf("invalid world adapter config case %d accepted: %+v", i, x)
		}
	}
}

func TestEnabledLLMActionLoopConfigRoundTripAndHash(t *testing.T) {
	c := config.Default()
	c.LLMEnabled = true
	c.LLMThinkEveryS = config.DefaultLLMThinkEveryS
	c.LLMTimeoutMs = config.DefaultLLMTimeoutMs
	c.LLMActionLoop = true
	if err := c.Validate(); err != nil {
		t.Fatalf("enabled action-loop config should be valid: %v", err)
	}
	h, err := c.Hash()
	if err != nil || len(h) != 64 {
		t.Fatalf("action-loop Hash = %q, %v", h, err)
	}
	advisory := c
	advisory.LLMActionLoop = false
	ah, err := advisory.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if h == ah {
		t.Fatal("llm_action_loop must change the config hash")
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"llm_action_loop":true`) {
		t.Fatalf("llm_action_loop did not serialize: %s", b)
	}
	def, err := json.Marshal(config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(def), "llm_action_loop") {
		t.Fatalf("default config must omit llm_action_loop: %s", def)
	}
}

func TestEnabledHabitatConfigRoundTripAndHash(t *testing.T) {
	c := config.Default()
	c.HabitatEnabled = true
	if err := c.Validate(); err != nil {
		t.Fatalf("enabled habitat config should be valid: %v", err)
	}
	h, err := c.Hash()
	if err != nil || len(h) != 64 {
		t.Fatalf("enabled habitat Hash = %q, %v", h, err)
	}
	const defaultHash = "c13745fb45f5735512ffce24d7e43b2f9d89c0fce91b41fb94c6712383368723"
	if h == defaultHash {
		t.Fatal("enabled habitat config must have a distinct hash")
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var out config.Config
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if !out.HabitatEnabled {
		t.Fatalf("habitat_enabled did not round-trip: %s", b)
	}
}

func TestEnabledWorldAdapterConfigRoundTripAndHash(t *testing.T) {
	c := config.Default()
	c.WorldAdapter = config.WorldAdapterWorkspace
	if err := c.Validate(); err != nil {
		t.Fatalf("workspace adapter config should be valid with LLM disabled: %v", err)
	}
	h, err := c.Hash()
	if err != nil || len(h) != 64 {
		t.Fatalf("workspace adapter Hash = %q, %v", h, err)
	}
	if h == "c13745fb45f5735512ffce24d7e43b2f9d89c0fce91b41fb94c6712383368723" {
		t.Fatal("workspace adapter config must have a distinct hash")
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"world_adapter":"workspace"`) {
		t.Fatalf("world_adapter did not serialize: %s", b)
	}
	def, err := json.Marshal(config.Default())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(def), "world_adapter") {
		t.Fatalf("default config must omit world_adapter: %s", def)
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
		{"disabled LLM with cadence", func(c *config.Config) { c.LLMThinkEveryS = 300 }},
		{"disabled LLM with timeout", func(c *config.Config) { c.LLMTimeoutMs = 15000 }},
		{"disabled LLM with remote", func(c *config.Config) { c.LLMAllowRemote = true }},
		{"disabled LLM with action loop", func(c *config.Config) { c.LLMActionLoop = true }},
		{"unknown world adapter", func(c *config.Config) { c.WorldAdapter = "remote-http" }},
		{"world adapter bad case", func(c *config.Config) { c.WorldAdapter = "Workspace" }},
		{"enabled LLM without cadence", func(c *config.Config) { c.LLMEnabled = true; c.LLMTimeoutMs = 15000 }},
		{"enabled LLM without timeout", func(c *config.Config) { c.LLMEnabled = true; c.LLMThinkEveryS = 300 }},
		{"enabled LLM cadence too small", func(c *config.Config) { c.LLMEnabled = true; c.LLMThinkEveryS = 9; c.LLMTimeoutMs = 15000 }},
		{"enabled LLM cadence too large", func(c *config.Config) { c.LLMEnabled = true; c.LLMThinkEveryS = 86401; c.LLMTimeoutMs = 15000 }},
		{"enabled LLM timeout too small", func(c *config.Config) { c.LLMEnabled = true; c.LLMThinkEveryS = 300; c.LLMTimeoutMs = 99 }},
		{"enabled LLM timeout too large", func(c *config.Config) { c.LLMEnabled = true; c.LLMThinkEveryS = 300; c.LLMTimeoutMs = 60001 }},
		{"enabled LLM NaN cadence", func(c *config.Config) { c.LLMEnabled = true; c.LLMThinkEveryS = math.NaN(); c.LLMTimeoutMs = 15000 }},
		{"enabled LLM negative zero cadence", func(c *config.Config) {
			c.LLMEnabled = true
			c.LLMThinkEveryS = math.Copysign(0, -1)
			c.LLMTimeoutMs = 15000
		}},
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
