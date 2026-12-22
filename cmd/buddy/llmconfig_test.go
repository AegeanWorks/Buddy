package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/store"
)

func TestOrganismConfigRoundTripAndDefaultFallback(t *testing.T) {
	dir := t.TempDir()
	cfg, err := loadOrganismConfig(dir)
	if err != nil {
		t.Fatalf("missing config should fall back to default: %v", err)
	}
	if cfg != config.Default() {
		t.Fatal("missing config did not return config.Default()")
	}

	want := config.Default()
	want.LLMEnabled = true
	want.LLMThinkEveryS = 120
	want.LLMTimeoutMs = 2500
	want.LLMAllowRemote = true
	if err := writeOrganismConfig(dir, want); err != nil {
		t.Fatalf("writeOrganismConfig: %v", err)
	}
	got, err := loadOrganismConfig(dir)
	if err != nil {
		t.Fatalf("loadOrganismConfig: %v", err)
	}
	if got != want {
		t.Fatalf("config roundtrip mismatch:\n got %+v\nwant %+v", got, want)
	}
	raw, err := os.ReadFile(organismConfigPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	var env configEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("config file is not valid JSON: %v", err)
	}
	if env.Version != configFileVersion {
		t.Fatalf("config version = %d, want %d", env.Version, configFileVersion)
	}
}

func TestLoadOrganismConfigRefusesBadEnvelopes(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 120
	cfg.LLMTimeoutMs = 2500
	body, err := encodeConfigFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	path := organismConfigPath(dir)

	cases := []struct {
		name string
		body []byte
		want string
	}{
		{"bad json", []byte(`{"version":1,"config":`), "invalid JSON"},
		{"unknown field", []byte(`{"version":1,"config":{},"extra":1}`), "invalid JSON"},
		{"unsupported version", []byte(`{"version":2,"config":{}}`), "unsupported version"},
		{"trailing data", append(append([]byte{}, body...), []byte("{}")...), "trailing JSON data"},
		{"invalid config", []byte(`{"version":1,"config":{"time_scale":0}}`), "config"},
		{"oversized", append(make([]byte, maxConfigFileBytes+1), '\n'), "exceeds"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, tc.body, 0o600); err != nil {
				t.Fatal(err)
			}
			_, err := loadOrganismConfig(dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("load error = %v, want substring %q", err, tc.want)
			}
			// Refusal must not modify the file.
			after, rerr := os.ReadFile(path)
			if rerr != nil {
				t.Fatal(rerr)
			}
			if string(after) != string(tc.body) {
				t.Fatal("loadOrganismConfig modified the refused file")
			}
		})
	}
}

func TestLoadOrganismConfigRefusesHardLink(t *testing.T) {
	dir := t.TempDir()
	if err := writeOrganismConfig(dir, config.Default()); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "alias.json")
	if err := os.Link(organismConfigPath(dir), link); err != nil {
		t.Skipf("hard link unsupported on this filesystem: %v", err)
	}
	if _, err := loadOrganismConfig(dir); err == nil || !strings.Contains(err.Error(), "plain regular single-link") {
		t.Fatalf("hard-linked config should be refused, got %v", err)
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if _, err := loadOrganismConfig(dir); err != nil {
		t.Fatalf("config should load after removing the alias: %v", err)
	}
}

func TestInitLLMFlagsRequireLLM(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	err := doInit([]string{"-dir", filepath.Join(dir, "state"), "-world", world, "-llm-every-s", "60"})
	if err == nil || !strings.Contains(err.Error(), "require -llm") {
		t.Fatalf("doInit error = %v, want require -llm", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "state", configFileName)); statErr == nil {
		t.Fatal("usage error must not write config")
	}
}

func TestInitLLMConfigAndAlreadyInitializedNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	p := &paths{dir: state, world: world}
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "120", "-llm-timeout-ms", "2500"}); err != nil {
		t.Fatalf("init --llm: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LLMEnabled || cfg.LLMThinkEveryS != 120 || cfg.LLMTimeoutMs != 2500 || cfg.LLMAllowRemote {
		t.Fatalf("persisted LLM config = %+v", cfg)
	}
	// Genesis must carry the LLM-enabled config hash.
	if _, _, _, rerr := readModel(p); rerr != nil {
		t.Fatalf("readModel after init: %v", rerr)
	}
	recs, rerr := store.ReadSequenced(eventsPath(state))
	if rerr != nil {
		t.Fatal(rerr)
	}
	if len(recs) != 1 || recs[0].Kind != "Genesis" {
		t.Fatalf("init records = %+v", recs)
	}
	gen, ok := recs[0].Event.(core.Genesis)
	if !ok {
		t.Fatalf("first event = %T", recs[0].Event)
	}
	wantHash, err := cfg.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if gen.ConfigHash != wantHash {
		t.Fatalf("genesis config hash = %s, want %s", gen.ConfigHash, wantHash)
	}
	// A second non-force init without --llm must not overwrite the existing config.
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("second init: %v", err)
	}
	after, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if !after.LLMEnabled || after.LLMThinkEveryS != 120 || after.LLMTimeoutMs != 2500 {
		t.Fatalf("second init overwrote config: %+v", after)
	}
}

func TestInitForceArchivesConfig(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "60", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatalf("init --llm: %v", err)
	}
	before, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world, "-force"}); err != nil {
		t.Fatalf("init --force: %v", err)
	}
	after, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if after != config.Default() {
		t.Fatalf("force init config = %+v, want default", after)
	}
	matches, err := filepath.Glob(organismConfigPath(state) + ".sealed-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("sealed config files = %v, want 1", matches)
	}
	sealed, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	var env configEnvelope
	if err := json.Unmarshal(sealed, &env); err != nil {
		t.Fatal(err)
	}
	if env.Config != before {
		t.Fatalf("sealed config = %+v, want %+v", env.Config, before)
	}
}

func TestReadModelRejectsConfigHashMismatch(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	p := &paths{dir: state, world: world}
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "60", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatal(err)
	}
	if err := writeOrganismConfig(state, config.Default()); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := readModel(p)
	if err == nil || !strings.Contains(err.Error(), "config hash mismatch") {
		t.Fatalf("readModel error = %v, want config hash mismatch", err)
	}
}

func TestInitLLMActionLoopFlag(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")

	// -llm-action-loop requires -llm.
	err := doInit([]string{"-dir", state, "-world", world, "-llm-action-loop"})
	if err == nil || !strings.Contains(err.Error(), "require -llm") {
		t.Fatalf("-llm-action-loop without -llm error = %v", err)
	}
	if _, serr := os.Stat(state); serr == nil {
		t.Fatal("refused init created a state dir")
	}

	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "60", "-llm-timeout-ms", "2000", "-llm-action-loop"}); err != nil {
		t.Fatalf("init -llm -llm-action-loop: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.LLMEnabled || !cfg.LLMActionLoop || cfg.LLMThinkEveryS != 60 || cfg.LLMTimeoutMs != 2000 {
		t.Fatalf("persisted action-loop config = %+v", cfg)
	}
	// Genesis carries the action-loop config hash.
	if _, _, _, rerr := readModel(&paths{dir: state, world: world}); rerr != nil {
		t.Fatalf("readModel after action-loop init: %v", rerr)
	}
	// Enabling the action loop on an advisory organism is refused as immutable.
	dir2 := t.TempDir()
	state2 := filepath.Join(dir2, "state")
	world2 := filepath.Join(dir2, "world")
	if err := doInit([]string{"-dir", state2, "-world", world2, "-llm", "-llm-every-s", "60", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatal(err)
	}
	err = doInit([]string{"-dir", state2, "-world", world2, "-llm", "-llm-action-loop"})
	if err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("enabling action loop on existing organism error = %v, want immutable refusal", err)
	}
	if after, lerr := loadOrganismConfig(state2); lerr != nil || after.LLMActionLoop {
		t.Fatalf("refused init changed config: %+v err=%v", after, lerr)
	}
	// Advisory organism with no action loop stays valid after restart load.
	cfg2, err := loadOrganismConfig(state2)
	if err != nil || cfg2.LLMActionLoop || !cfg2.LLMEnabled {
		t.Fatalf("advisory config after refusal = %+v err=%v", cfg2, err)
	}
}

func TestSimulateRefusesLLMEnabledConfig(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	state := filepath.Join(dir, "state")
	if err := doInit([]string{"-dir", state, "-world", world, "-llm", "-llm-every-s", "60", "-llm-timeout-ms", "2000"}); err != nil {
		t.Fatal(err)
	}
	err := doSimulate([]string{"-dir", state, "-world", world, "-n", "0"})
	if err == nil || !strings.Contains(err.Error(), "simulate refuses LLM-enabled") {
		t.Fatalf("simulate error = %v, want LLM refusal", err)
	}
	var he hintError
	if !errors.As(err, &he) || he.fix == "" {
		t.Fatalf("simulate refusal should carry a Fix hint, got %#v", err)
	}
	recs, rerr := store.ReadSequenced(eventsPath(state))
	if rerr != nil {
		t.Fatal(rerr)
	}
	if len(recs) != 1 {
		t.Fatalf("simulate refusal must not append events; records=%d", len(recs))
	}
}
