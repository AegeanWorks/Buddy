package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"buddy/internal/config"
	"buddy/internal/shell/think"
)

const (
	configFileName     = "config.json"
	configFileVersion  = 1
	maxConfigFileBytes = 64 * 1024
)

type configEnvelope struct {
	Version int           `json:"version"`
	Config  config.Config `json:"config"`
}

func organismConfigPath(dir string) string {
	return filepath.Join(dir, configFileName)
}

func encodeConfigFile(cfg config.Config) ([]byte, error) {
	body, err := json.Marshal(configEnvelope{Version: configFileVersion, Config: cfg})
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

func syncConfigDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	serr := d.Sync()
	cerr := d.Close()
	if runtime.GOOS == "windows" {
		return nil
	}
	if serr != nil {
		return serr
	}
	return cerr
}

func loadOrganismConfig(dir string) (config.Config, error) {
	path := organismConfigPath(dir)
	li, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return config.Default(), nil
		}
		return config.Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() || hasExtraLink(path) {
		return config.Config{}, hinted(
			fmt.Errorf("config %s is not a plain regular single-link file", path),
			"replace config.json with a plain file or remove it so Buddy can use the default config")
	}
	if li.Size() > maxConfigFileBytes {
		return config.Config{}, hinted(
			fmt.Errorf("config %s exceeds %d bytes (got %d)", path, maxConfigFileBytes, li.Size()),
			"restore the original config.json or re-init the organism with --force")
	}
	f, err := os.Open(path)
	if err != nil {
		return config.Config{}, fmt.Errorf("config %s: %w", path, err)
	}
	defer f.Close()
	fi, ferr := f.Stat()
	if ferr != nil {
		return config.Config{}, fmt.Errorf("config %s: %w", path, ferr)
	}
	if !fi.Mode().IsRegular() || !os.SameFile(li, fi) {
		return config.Config{}, hinted(
			fmt.Errorf("config %s changed identity while opening", path),
			"replace config.json with a plain file and retry")
	}
	data, rerr := io.ReadAll(io.LimitReader(f, maxConfigFileBytes+1))
	if rerr != nil {
		return config.Config{}, fmt.Errorf("config %s: %w", path, rerr)
	}
	if len(data) > maxConfigFileBytes {
		return config.Config{}, hinted(
			fmt.Errorf("config %s exceeds %d bytes", path, maxConfigFileBytes),
			"restore the original config.json or re-init the organism with --force")
	}
	var env configEnvelope
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if derr := dec.Decode(&env); derr != nil {
		return config.Config{}, hinted(
			fmt.Errorf("config %s is invalid JSON: %v", path, derr),
			"restore the original config.json or re-init the organism with --force")
	}
	var extra any
	if terr := dec.Decode(&extra); terr != io.EOF {
		if terr == nil {
			return config.Config{}, hinted(
				fmt.Errorf("config %s has trailing JSON data", path),
				"restore the original config.json or re-init the organism with --force")
		}
		return config.Config{}, hinted(
			fmt.Errorf("config %s is invalid JSON: %v", path, terr),
			"restore the original config.json or re-init the organism with --force")
	}
	if env.Version != configFileVersion {
		return config.Config{}, hinted(
			fmt.Errorf("config %s has unsupported version %d (want %d); refusing without modifying it",
				path, env.Version, configFileVersion),
			"use the binary version that created this organism or re-init with --force")
	}
	if verr := env.Config.Validate(); verr != nil {
		return config.Config{}, hinted(
			fmt.Errorf("config %s is invalid: %w", path, verr),
			"restore the original config.json or re-init the organism with --force")
	}
	return env.Config, nil
}

func newThinker(cfg config.Config) (think.Thinker, error) {
	if !cfg.LLMEnabled {
		return nil, nil
	}
	c, err := think.NewClient(cfg, os.Getenv)
	if err != nil {
		return nil, hinted(fmt.Errorf("LLM provider configuration: %w", err),
			"set BUDDY_LLM_URL and BUDDY_LLM_MODEL (and optional BUDDY_LLM_API_KEY), or initialize the organism without -llm")
	}
	return c, nil
}

func writeOrganismConfig(dir string, cfg config.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	body, err := encodeConfigFile(cfg)
	if err != nil {
		return err
	}
	if len(body) > maxConfigFileBytes {
		return fmt.Errorf("encoded config exceeds %d bytes", maxConfigFileBytes)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	target := organismConfigPath(dir)
	if li, lerr := os.Lstat(target); lerr == nil {
		if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() || hasExtraLink(target) {
			return hinted(
				fmt.Errorf("refusing to replace unsafe config path %s", target),
				"remove the linked/non-regular config.json or choose a fresh state dir")
		}
	} else if !os.IsNotExist(lerr) {
		return lerr
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		return err
	}
	cleanup = false
	return syncConfigDir(dir)
}
