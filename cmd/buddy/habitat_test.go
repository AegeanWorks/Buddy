package main

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/shell/store"
)

func TestInitHabitatPersistsConfigAndRefusesExisting(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-habitat"}); err != nil {
		t.Fatalf("init -habitat: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.HabitatEnabled {
		t.Fatal("init -habitat did not persist HabitatEnabled")
	}
	_, st, recs, err := readModel(&paths{dir: state, world: world})
	if err != nil {
		t.Fatal(err)
	}
	if st.Habitat == nil || len(recs) == 0 {
		t.Fatalf("habitat not initialized in folded state: %+v", st.Habitat)
	}
	before, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	err = doInit([]string{"-dir", state, "-world", world, "-habitat"})
	if err == nil || !strings.Contains(err.Error(), "already initialized") {
		t.Fatalf("init -habitat on existing error = %v", err)
	}
	var he hintError
	if !errors.As(err, &he) || !strings.Contains(he.fix, "--force") {
		t.Fatalf("refusal should hint --force, got %#v", err)
	}
	after, err := store.ReadSequenced(eventsPath(state))
	if err != nil || len(after) != len(before) {
		t.Fatalf("refused init changed log: %d -> %d (err=%v)", len(before), len(after), err)
	}
	if err := doInit([]string{"-dir", state, "-world", world, "-habitat", "-force"}); err != nil {
		t.Fatalf("force re-init habitat: %v", err)
	}
	cfg, err = loadOrganismConfig(state)
	if err != nil || !cfg.HabitatEnabled {
		t.Fatalf("force init lost habitat config: %+v err=%v", cfg, err)
	}
}

func TestInitHabitatRefusesDefaultOrganism(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	err := doInit([]string{"-dir", state, "-world", world, "-habitat"})
	if err == nil || !strings.Contains(err.Error(), "already initialized") {
		t.Fatalf("init -habitat on default organism error = %v", err)
	}
	var he hintError
	if !errors.As(err, &he) || !strings.Contains(he.fix, "--force") {
		t.Fatalf("refusal should hint --force, got %#v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil || cfg.HabitatEnabled {
		t.Fatalf("refused init changed config: %+v err=%v", cfg, err)
	}
}

func TestHabitatConfigTamperRejected(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-habitat"}); err != nil {
		t.Fatalf("init -habitat: %v", err)
	}
	path := organismConfigPath(state)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(b), `"habitat_enabled":true`, `"habitat_enabled":false`, 1)
	if tampered == string(b) {
		t.Fatalf("habitat_enabled=true not found in %s", b)
	}
	if err := os.WriteFile(path, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, _, err = readModel(&paths{dir: state, world: world})
	if err == nil || !strings.Contains(err.Error(), "config hash mismatch") {
		t.Fatalf("tampered habitat config was not rejected: %v", err)
	}
}

func TestHabitatHelpMentionsFlag(t *testing.T) {
	out, err := captureCLI(t, func() error {
		return doInit([]string{"-h"})
	})
	if !errors.Is(err, errHelp) {
		t.Fatalf("doInit -h error = %v, want errHelp", err)
	}
	if !strings.Contains(out, "-habitat") || !strings.Contains(usageText, "-habitat") {
		t.Fatalf("habitat flag missing from help/usage:\n%s", out)
	}
}

func TestHabitatSimulateAndSurfaces(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world, "-habitat"}); err != nil {
		t.Fatalf("init -habitat: %v", err)
	}
	out, err := captureCLI(t, func() error {
		return doSimulate([]string{"-dir", state, "-world", world, "-n", "300", "-dt", "500"})
	})
	if err != nil {
		t.Fatalf("simulate habitat: %v\n%s", err, out)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(out), &summary); err != nil {
		t.Fatalf("simulate output is not JSON: %v\n%s", err, out)
	}
	hab, ok := summary["habitat"].(map[string]any)
	if !ok {
		t.Fatalf("simulate summary missing habitat: %v", summary)
	}
	if hab["place"] != "den" && hab["place"] != "grove" {
		t.Fatalf("habitat place = %v", hab["place"])
	}
	for _, key := range []string{"moves", "forages", "eats"} {
		v, ok := hab[key].(float64)
		if !ok || v < 1 {
			t.Fatalf("habitat %s = %v, want positive", key, hab[key])
		}
	}
	hunger, ok := hab["hunger"].(float64)
	if !ok || hunger < 0 || hunger > 1 {
		t.Fatalf("habitat hunger = %v", hab["hunger"])
	}
	_, st, recs, err := readModel(&paths{dir: state, world: world})
	if err != nil {
		t.Fatal(err)
	}
	if st.Habitat == nil || st.Habitat.Eats < 1 {
		t.Fatalf("simulated habitat state has no eats: %+v", st.Habitat)
	}
	habEvents := 0
	for _, rec := range recs {
		if _, ok := rec.Event.(core.HabitatAction); ok {
			habEvents++
		}
	}
	if habEvents < 1 {
		t.Fatal("simulated log has no HabitatAction records")
	}

	status, err := captureCLI(t, func() error {
		return doStatus([]string{"-dir", state, "-world", world})
	})
	if err != nil || !strings.Contains(status, "habitat = place=") || !strings.Contains(status, `"habitat"`) {
		t.Fatalf("status did not show habitat (err=%v):\n%s", err, status)
	}
	self, err := captureCLI(t, func() error {
		return doSelf([]string{"-dir", state, "-world", world})
	})
	if err != nil || !strings.Contains(self, "habitat: place=") {
		t.Fatalf("self did not show habitat (err=%v):\n%s", err, self)
	}
	narr, err := captureCLI(t, func() error {
		return doNarrative([]string{"-dir", state, "-world", world})
	})
	if err != nil || !strings.Contains(narr, "habitat action") {
		t.Fatalf("narrative did not cite habitat (err=%v):\n%s", err, narr)
	}
}

func TestDefaultOrganismOmitsHabitatOutputs(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil || cfg.HabitatEnabled {
		t.Fatalf("default config unexpectedly enables habitat: %+v err=%v", cfg, err)
	}
	out, err := captureCLI(t, func() error {
		return doSimulate([]string{"-dir", state, "-world", world, "-n", "20", "-dt", "500"})
	})
	if err != nil {
		t.Fatal(err)
	}
	var summary map[string]any
	if err := json.Unmarshal([]byte(out), &summary); err != nil {
		t.Fatal(err)
	}
	if _, ok := summary["habitat"]; ok {
		t.Fatalf("disabled habitat appeared in simulate summary: %v", summary)
	}
	status, _ := captureCLI(t, func() error {
		return doStatus([]string{"-dir", state, "-world", world})
	})
	if strings.Contains(status, "habitat = ") {
		t.Fatalf("disabled habitat appeared in status:\n%s", status)
	}
	self, _ := captureCLI(t, func() error {
		return doSelf([]string{"-dir", state, "-world", world})
	})
	if strings.Contains(self, "habitat:") {
		t.Fatalf("disabled habitat appeared in self:\n%s", self)
	}
}

func TestInitCombinedLLMAndHabitatRefusal(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	err := doInit([]string{"-dir", state, "-world", world, "-llm", "-habitat"})
	if err == nil || !strings.Contains(err.Error(), "LLM/habitat") {
		t.Fatalf("combined refusal error = %v", err)
	}
	var he hintError
	if !errors.As(err, &he) || !strings.Contains(he.fix, "--force") {
		t.Fatalf("combined refusal should hint --force, got %#v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil || cfg.HabitatEnabled || cfg.LLMEnabled {
		t.Fatalf("refused init changed config: %+v err=%v", cfg, err)
	}
}

func TestSeedWorldNotesRefusesLinkedNote(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	outside := filepath.Join(dir, "outside")
	notes := filepath.Join(world, "notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	escaped := filepath.Join(outside, "escaped.md")
	if err := os.Symlink(escaped, filepath.Join(notes, "self.md")); err != nil {
		t.Skipf("symlink unavailable on host: %v", err)
	}
	if err := seedWorldNotes(world, "org", "curious", 1); err == nil {
		t.Fatal("seeding notes through a dangling symlink succeeded")
	}
	if _, err := os.Stat(escaped); err == nil {
		t.Fatalf("seed wrote outside world: %s", escaped)
	}
}

func TestInitRefusesLinkedWorldDir(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	outside := filepath.Join(dir, "outside")
	if err := os.MkdirAll(world, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(world, "inbox")); err != nil {
		t.Skipf("symlink unavailable on host: %v", err)
	}
	err := doInit([]string{"-dir", state, "-world", world})
	if err == nil || !strings.Contains(err.Error(), "unsafe entry") {
		t.Fatalf("init with linked world/inbox error = %v", err)
	}
	if _, statErr := os.Stat(eventsPath(state)); statErr == nil {
		t.Fatal("failed init left an events log")
	}
}

func TestInitSeedFailureLeavesUninitialized(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(filepath.Join(world, "notes", "self.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := doInit([]string{"-dir", state, "-world", world})
	if err == nil {
		t.Fatal("init with directory self.md seed succeeded")
	}
	existing, ierr := inspectExistingOrganism(&paths{dir: state, world: world})
	if ierr != nil || existing {
		t.Fatalf("failed seed left an initialized organism: existing=%v err=%v", existing, ierr)
	}
	if _, statErr := os.Stat(organismConfigPath(state)); statErr == nil {
		t.Fatal("failed seed wrote organism config")
	}
	if b, statErr := os.ReadFile(eventsPath(state)); statErr == nil && len(b) != 0 {
		t.Fatalf("failed seed wrote events: %d bytes", len(b))
	}
	if _, statErr := os.Stat(filepath.Join(world, "notes", "note-1.md")); statErr == nil {
		t.Fatal("failed seed left rolled-back note-1.md behind")
	}
	if err := os.Remove(filepath.Join(world, "notes", "self.md")); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("retry init after fixing seed did not succeed: %v", err)
	}
}

func TestInitRefusalDoesNotRecreateWorld(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	if err := os.RemoveAll(world); err != nil {
		t.Fatal(err)
	}
	err := doInit([]string{"-dir", state, "-world", world, "-habitat"})
	if err == nil || !strings.Contains(err.Error(), "already initialized") {
		t.Fatalf("habitat refusal error = %v", err)
	}
	if _, statErr := os.Stat(world); statErr == nil {
		t.Fatal("refused init recreated the world directory")
	}
}

func TestStatusJSONGuardsInvalidHabitat(t *testing.T) {
	st := core.NewState()
	st.Habitat = &habitat.State{Place: habitat.PlaceDen, Hunger: math.NaN(), Carrying: habitat.CarryCap + 1}
	view, invalid := statusStateForJSON(st)
	if !invalid || view.Habitat != nil {
		t.Fatalf("invalid status state view = %+v invalid=%v", view.Habitat, invalid)
	}
	b, err := json.MarshalIndent(map[string]any{"state": view, "habitat_invalid": invalid}, "", "  ")
	if err != nil || strings.Contains(string(b), "NaN") {
		t.Fatalf("invalid status JSON: err=%v body=%s", err, b)
	}
	valid := core.NewState()
	h := habitat.New()
	valid.Habitat = &h
	view, invalid = statusStateForJSON(valid)
	if invalid || view.Habitat == nil {
		t.Fatal("valid habitat was stripped from status JSON state")
	}
}

func TestSeedWorldNotesRefusesHardlinkedNote(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	outside := filepath.Join(dir, "outside")
	notes := filepath.Join(world, "notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(outside, "self.md")
	if err := os.WriteFile(target, []byte("outside content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(notes, "self.md")
	if err := os.Link(target, link); err != nil {
		t.Skipf("hard links unavailable on host: %v", err)
	}
	if err := seedWorldNotes(world, "org", "curious", 1); err == nil {
		t.Fatal("seeding notes through a hard-linked note succeeded")
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != "outside content\n" {
		t.Fatalf("outside hardlink target changed: %q err=%v", b, err)
	}
}

func TestInitCorruptEventsLogDoesNotCreateWorld(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	bad := `{"seq":1,"type":"Genesis","payload":{},"prev":"","hash":"deadbeef"}` + "\n" +
		`{"seq":2,"type":"Tick","payload":{"ts":1,"dt":0},"prev":"","hash":"cafebabe"}` + "\n"
	if err := os.WriteFile(eventsPath(state), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world}); err == nil {
		t.Fatal("init with corrupt events log succeeded")
	}
	if _, err := os.Stat(world); err == nil {
		t.Fatal("init with corrupt events log created world directory")
	}
	if err := doInit([]string{"-dir", state, "-world", world, "-habitat"}); err == nil {
		t.Fatal("init -habitat with corrupt events log succeeded")
	} else if !strings.Contains(err.Error(), "corrupt") || strings.Contains(err.Error(), "immutable") {
		t.Fatalf("init -habitat corrupt log error misdiagnosed: %v", err)
	}
	if _, err := os.Stat(world); err == nil {
		t.Fatal("init -habitat with corrupt events log created world directory")
	}
}

func TestInitNoFlagExistingDoesNotRecreateWorld(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	if err := os.RemoveAll(world); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("repeat init on events-only organism: %v", err)
	}
	if _, statErr := os.Stat(world); statErr == nil {
		t.Fatal("repeat no-flag init recreated the world directory")
	}
}

func TestInitForceSeedFailurePreservesOldOrganism(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	beforeCfg, err := os.ReadFile(organismConfigPath(state))
	if err != nil {
		t.Fatal(err)
	}
	beforeRecs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	self := filepath.Join(world, "notes", "self.md")
	if err := os.Remove(self); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(self, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world, "-force"}); err == nil {
		t.Fatal("force init with seed failure succeeded")
	}
	afterCfg, err := os.ReadFile(organismConfigPath(state))
	if err != nil || string(afterCfg) != string(beforeCfg) {
		t.Fatalf("force seed failure changed config: err=%v", err)
	}
	afterRecs, err := store.ReadSequenced(eventsPath(state))
	if err != nil || len(afterRecs) != len(beforeRecs) {
		t.Fatalf("force seed failure changed log: %d -> %d err=%v", len(beforeRecs), len(afterRecs), err)
	}
	entries, err := os.ReadDir(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), ".sealed-") {
			t.Fatalf("force seed failure archived old state: %s", e.Name())
		}
	}
}

func TestCheckConfigForStateRecoversFromCorruptSnapshot(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	cfg, err := loadOrganismConfig(state)
	if err != nil {
		t.Fatal(err)
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil || len(recs) == 0 {
		t.Fatalf("read events: %v", err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, r := range recs {
		evs = append(evs, r.Event)
	}
	if err := os.WriteFile(store.SnapshotPath(state), []byte(`{"bad":true`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := checkConfigForState(&paths{dir: state, world: world}, cfg, evs); err != nil {
		t.Fatalf("recoverable corrupt snapshot blocked config check: %v", err)
	}
	other := cfg
	other.SeedNotes++
	if err := checkConfigForState(&paths{dir: state, world: world}, other, evs); err == nil || !strings.Contains(err.Error(), "config hash mismatch") {
		t.Fatalf("mismatched config was not rejected via genesis fallback: %v", err)
	}
}

func TestInitKillNonFileFailsBeforeWorld(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(filepath.Join(state, "kill"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "kill", "x.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-dir", state, "-world", world},
		{"-dir", state, "-world", world, "-force"},
	} {
		err := doInit(args)
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("init %v with kill directory error = %v", args, err)
		}
		var he hintError
		if !errors.As(err, &he) || !strings.Contains(he.fix, "remove") {
			t.Fatalf("init %v kill error lacks remove hint: %v", args, err)
		}
		if _, statErr := os.Stat(world); statErr == nil {
			t.Fatalf("init %v with kill directory created world", args)
		}
	}
}

func TestInitFreshClearsStaleKill(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	kill := filepath.Join(state, "kill")
	if err := os.WriteFile(kill, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("init with stale kill: %v", err)
	}
	if _, err := os.Stat(kill); err == nil {
		t.Fatal("fresh init left stale kill file")
	}
}

func TestSeedWorldNotesRejectsEmptyExistingNote(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	notes := filepath.Join(world, "notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notes, "self.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := seedWorldNotes(world, "org", "curious", 1); err == nil {
		t.Fatal("seed accepted an existing empty note")
	}
	if _, err := os.Stat(filepath.Join(notes, "note-1.md")); err == nil {
		t.Fatal("failed seed left rolled-back note-1.md behind")
	}
}

func TestInitTornTailRepairsEventsOnlyLog(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("default init: %v", err)
	}
	if err := os.RemoveAll(world); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	torn := []byte(`{"seq":2,"type":"Tick","payload":{"ts":1`)
	if err := os.WriteFile(eventsPath(state), append(raw, torn...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatalf("repeat init with torn tail: %v", err)
	}
	clean, err := os.ReadFile(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(clean), string(torn)) {
		t.Fatal("repeat init left torn tail bytes in the events log")
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0].Kind != "Genesis" || recs[1].Kind != "LogTruncated" {
		t.Fatalf("expected Genesis + LogTruncated after torn-tail init repair, got %v", recs)
	}
	if st := foldLog(t, state); st.LogTruncations != 1 {
		t.Fatalf("expected LogTruncations=1 after init repair, got %d", st.LogTruncations)
	}
	if _, statErr := os.Stat(world); statErr == nil {
		t.Fatal("torn-tail init repair recreated the world directory")
	}
}
