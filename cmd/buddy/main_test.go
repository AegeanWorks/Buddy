package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
)

// Read-only commands must never write to the log. An orphan EffectPlanned (crash
// mid-effect, artifact present) is reconciled only by the write path (run/simulate)
// — status/self/narrative must leave the log untouched, and the write path must
// only reconcile while holding the state-dir lock.
func TestReadModelDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(filepath.Join(world, "journal"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate a crashed run: the journal artifact exists and the plan is logged,
	// but no EffectDone was written.
	eff := effect.New(world)
	body := "2026-01-01T00:00:00Z | noticed self | felt energy=0.1 curiosity=0.2 | chose self | because idle\n"
	req := core.EffectRequested{ID: "e-0000000000000a01", Type: "write-journal", KindName: "self"}
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatal(err)
	}
	if r := eff.Run(req, plan, body); !r.OK {
		t.Fatalf("run effect: %+v", r)
	}

	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	s, _, err := store.Open(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "ro-test"},
		core.EffectPlanned{ID: plan.ID, Type: plan.Type, Path: plan.Path, ContentHash: plan.ContentHash},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	p := &paths{dir: stateDir, world: world}
	before, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}

	// Read-only path: must not write, even though an orphan is present.
	_, _, recs, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != len(before) {
		t.Fatalf("readModel changed record count: %d -> %d", len(before), len(recs))
	}
	afterRead, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRead) != len(before) {
		t.Fatalf("readModel wrote to the log: %d -> %d records", len(before), len(afterRead))
	}

	// Write path (caller holds the lock): reconciles the orphan with one record.
	lock, err := store.AcquireLock(filepath.Join(stateDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	_, st, s2, _, err := loadWrite(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if len(st.JournalRefs) != 1 {
		t.Fatalf("loadWrite should reconcile the orphan: journalRefs=%d", len(st.JournalRefs))
	}
	final, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(final) != len(before)+1 {
		t.Fatalf("expected exactly one reconciliation record: %d -> %d", len(before), len(final))
	}
}

// A torn tail (crash mid-write) is recovered by the write path: store.Open cuts it
// off and loadWrite logs a LogTruncated event (the one sanctioned cut). The read
// path tolerates the torn tail WITHOUT writing or truncating.
func TestTornTailRecoveredAndLogged(t *testing.T) {
	dir := t.TempDir()
	world := filepath.Join(dir, "world")
	stateDir := filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := &paths{dir: stateDir, world: world}

	s, _, err := store.Open(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "torn"},
		core.Tick{Ts: 1, Dt: 1},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()

	// append a torn partial record (crash mid-write)
	raw, err := os.ReadFile(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	torn := []byte(`{"seq":3,"type":"Tick","payload":{"ts":2`)
	if err := os.WriteFile(eventsPath(stateDir), append(raw, torn...), 0o644); err != nil {
		t.Fatal(err)
	}

	// read path: returns the valid prefix, does NOT truncate the file
	_, _, recs, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("readModel should return the 2 valid records, got %d", len(recs))
	}
	afterRead, err := os.ReadFile(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(afterRead) != len(raw)+len(torn) {
		t.Fatalf("readModel must not truncate the log")
	}

	// write path (under the lock): truncates the torn tail and logs LogTruncated
	lock, err := store.AcquireLock(filepath.Join(stateDir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	_, st, s2, _, err := loadWrite(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	if st.LogTruncations != 1 {
		t.Fatalf("expected LogTruncations=1 after torn-tail boot, got %d", st.LogTruncations)
	}
	final, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	last := final[len(final)-1]
	if last.Kind != "LogTruncated" {
		t.Fatalf("expected the last record to be LogTruncated, got %s", last.Kind)
	}
}

// checkConfigHash: matching hash passes, mismatch fails, legacy empty hash passes.
func TestCheckConfigHash(t *testing.T) {
	cfg := config.Default()
	h, err := cfg.Hash()
	if err != nil {
		t.Fatal(err)
	}
	if err := checkConfigHash(cfg, []core.Event{core.Genesis{OrganismID: "b", ConfigHash: h}}); err != nil {
		t.Fatalf("matching hash must pass: %v", err)
	}
	if err := checkConfigHash(cfg, []core.Event{core.Genesis{OrganismID: "b", ConfigHash: "other"}}); err == nil {
		t.Fatal("mismatched hash must fail")
	}
	if err := checkConfigHash(cfg, []core.Event{core.Genesis{OrganismID: "b"}}); err != nil {
		t.Fatalf("legacy empty hash must pass: %v", err)
	}
	// A log must begin with Genesis: a chain without one has no immutable config.
	if err := checkConfigHash(cfg, []core.Event{core.Tick{Ts: 1, Dt: 1}}); err == nil {
		t.Fatal("log without a leading Genesis must fail")
	}
	if err := checkConfigHash(cfg, nil); err == nil {
		t.Fatal("empty log must fail")
	}
}

// Simulated ticks must land at ~real now, not in the future: otherwise `status`
// reports a false "clock jumped; tick timestamps are in the future" afterwards.
func TestSimulateDoesNotStampFutureTicks(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	before := time.Now().UnixMilli()
	const n = 200
	if err := doSimulate([]string{"-dir", state, "-world", world, "-n", "200"}); err != nil {
		t.Fatal(err)
	}
	after := time.Now().UnixMilli()
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	var ticks []int64
	for _, r := range recs {
		if tk, ok := r.Event.(core.Tick); ok {
			ticks = append(ticks, tk.Ts)
		}
	}
	if len(ticks) == 0 {
		t.Fatal("no ticks logged")
	}
	for i := 1; i < len(ticks); i++ {
		if ticks[i] < ticks[i-1] {
			t.Fatalf("tick timestamps not monotonic at %d: %d < %d", i, ticks[i], ticks[i-1])
		}
	}
	safeAfter := after + 1000
	if ticks[len(ticks)-1] > safeAfter {
		t.Fatalf("last simulated tick %d is in the future (after %d)", ticks[len(ticks)-1], safeAfter)
	}
	// 200 ticks * 500 ms: the first tick must be backdated near before - 99.5s.
	if minFirst := before - int64(n)*500 - 5000; ticks[0] < minFirst {
		t.Fatalf("first simulated tick %d is too far in the past (min %d)", ticks[0], minFirst)
	}
}

// Simulate must accept a single tick (the span check applies only for n > 1).
func TestSimulateAcceptsSingleTick(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	if err := doSimulate([]string{"-dir", state, "-world", world, "-n", "1"}); err != nil {
		t.Fatalf("simulate -n 1 must be accepted: %v", err)
	}
}

// Golden first-run: init seeds world/notes (SeedNotes notes + self.md), never
// inbox/, and a few ticks in the seeded world produce no journal spam.
func TestGoldenFirstRunSeedsNotesNoSpam(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	entries, err := os.ReadDir(filepath.Join(world, "notes"))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range entries {
		names[e.Name()] = true
	}
	if len(entries) != cfg.SeedNotes+1 {
		t.Fatalf("expected %d seeded notes + self.md, got %d: %v", cfg.SeedNotes, len(entries), names)
	}
	for i := 1; i <= cfg.SeedNotes; i++ {
		if name := fmt.Sprintf("note-%d.md", i); !names[name] {
			t.Errorf("missing seeded note %s", name)
		}
	}
	if !names["self.md"] {
		t.Errorf("missing seeded self.md")
	}
	inbox, err := os.ReadDir(filepath.Join(world, "inbox"))
	if err != nil {
		t.Fatal(err)
	}
	if len(inbox) != 0 {
		t.Fatalf("first-run seeds must not write inbox: %d entries", len(inbox))
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil || len(recs) == 0 {
		t.Fatalf("init did not write genesis: %v", err)
	}
	genesis, ok := recs[0].Event.(core.Genesis)
	if !ok {
		t.Fatalf("first record is %s, want Genesis", recs[0].Kind)
	}
	self, err := os.ReadFile(filepath.Join(world, "notes", "self.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(self), genesis.OrganismID) || !strings.Contains(string(self), genesis.SoftIdentity) {
		t.Errorf("self.md should name the genesis organism and identity, got: %s", self)
	}
	// No spam: notes are not inbox items, so a few ticks journal nothing.
	if err := doSimulate([]string{"-dir", state, "-world", world, "-n", "10"}); err != nil {
		t.Fatal(err)
	}
	journal, err := os.ReadDir(filepath.Join(world, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(journal) != 0 {
		t.Fatalf("first-run notes fired %d journal entries in a quiet 10-tick run", len(journal))
	}
}

// setupOrphanState creates an initialized state/world pair whose log ends with
// an EffectPlanned that has no EffectDone (crash between plan and outcome). The
// planned journal artifact is missing (or an escaping path when escaping=true).
func setupOrphanState(t *testing.T, escaping bool) (state, world string) {
	t.Helper()
	root := t.TempDir()
	state = filepath.Join(root, "state")
	world = filepath.Join(root, "world")
	for _, d := range []string{"inbox", "notes", "journal", "quarantine"} {
		if err := os.MkdirAll(filepath.Join(world, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	eff := effect.New(world)
	body := "2026-01-01T00:00:00Z | noticed self | felt energy=0.10 curiosity=0.20 | chose self | because idle\n"
	req := core.EffectRequested{ID: "e-0000000000000a01", Type: "write-journal", KindName: "noticed"}
	plan, err := eff.Plan(req, body)
	if err != nil {
		t.Fatal(err)
	}
	planned := core.EffectPlanned{ID: plan.ID, Type: plan.Type, Path: plan.Path, ContentHash: plan.ContentHash}
	if escaping {
		planned.Path = filepath.Join(root, "outside.md")
		if err := os.WriteFile(planned.Path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	s, _, err := store.Open(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{core.Genesis{OrganismID: "orphan-test"}, planned}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	return state, world
}

func foldLog(t *testing.T, state string) core.State {
	t.Helper()
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, r := range recs {
		evs = append(evs, r.Event)
	}
	st, _, _ := core.Reduce(config.Default(), core.NewState(), evs)
	return st
}

// A boot-created orphan halt must not be cleared by the same `buddy resume` that
// created it: the first resume reports the halt, a second explicit resume clears
// the now-persisted halt.
func TestResumeAfterOrphanDoesNotAutoClearBootHalt(t *testing.T) {
	cases := []struct {
		name       string
		escaping   bool
		wantReason core.HaltReason
	}{
		{"missing artifact", false, core.HaltAppend},
		{"escaping path", true, core.HaltVeto},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, world := setupOrphanState(t, tc.escaping)
			args := []string{"-dir", state, "-world", world}
			err := doResume(args)
			if err == nil {
				t.Fatal("first resume must report the boot-created halt, got nil")
			}
			var he hintError
			if !errors.As(err, &he) {
				t.Fatalf("expected hinted error, got %T %v", err, err)
			}
			if !strings.Contains(err.Error(), "orphaned") {
				t.Errorf("error should report the orphaned effect: %v", err)
			}
			recs, rerr := store.ReadSequenced(eventsPath(state))
			if rerr != nil {
				t.Fatal(rerr)
			}
			sawResume, sawFailed := false, false
			var haltReason core.HaltReason
			sawHalt := false
			for _, r := range recs {
				switch e := r.Event.(type) {
				case core.Resume:
					sawResume = true
				case core.EffectDone:
					if !e.OK {
						sawFailed = true
					}
				case core.Halted:
					sawHalt = true
					haltReason = e.Reason
				}
			}
			if sawResume {
				t.Fatal("first resume appended Resume and auto-cleared the fresh boot halt")
			}
			if !sawFailed || !sawHalt || haltReason != tc.wantReason {
				t.Fatalf("expected failed EffectDone + Halted{%v}, failed=%v halt=%v reason=%v", tc.wantReason, sawFailed, sawHalt, haltReason)
			}
			if st := foldLog(t, state); st.Mode != core.ModeHalt {
				t.Fatalf("log must fold to Halt after first resume, got mode %d", st.Mode)
			}
			// Second explicit resume: no new orphan, clears the persisted halt.
			if err := doResume(args); err != nil {
				t.Fatalf("second resume must clear the persisted halt: %v", err)
			}
			if st := foldLog(t, state); st.Mode != core.ModeAwake {
				t.Fatalf("second resume must leave the organism awake, got mode %d", st.Mode)
			}
		})
	}
}

// A sealed state dir is a dead end unless the operator knows the recovery path:
// `init --force` archives the old log and starts a fresh organism in the same dir.
func TestInitForceArchivesSealedLog(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	s, evs, err := store.Open(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) == 0 {
		t.Fatal("expected genesis after init")
	}
	if err := s.AppendGroup([]core.Event{core.Dead{Ts: 1}}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if st := foldLog(t, state); !st.Dead {
		t.Fatal("expected sealed state")
	}
	err = doRun([]string{"-dir", state, "-world", world, "-ticks", "1"})
	if err == nil {
		t.Fatal("sealed organism must refuse to run")
	}
	var he hintError
	if !errors.As(err, &he) || !strings.Contains(he.fix, "--force") {
		t.Fatalf("sealed error must point at init --force: %v", err)
	}
	if err := doInit([]string{"-dir", state, "-world", world, "--force"}); err != nil {
		t.Fatal(err)
	}
	archives, err := filepath.Glob(eventsPath(state) + ".sealed-*")
	if err != nil || len(archives) != 1 {
		t.Fatalf("expected one archived sealed log, got %v (err=%v)", archives, err)
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Kind != "Genesis" {
		t.Fatalf("force init must start a fresh Genesis-only log, got %d records", len(recs))
	}
	if st := foldLog(t, state); st.Dead || st.Mode != core.ModeAwake {
		t.Fatalf("fresh organism must be alive, got dead=%v mode=%d", st.Dead, st.Mode)
	}
	if err := doSimulate([]string{"-dir", state, "-world", world, "-n", "1"}); err != nil {
		t.Fatalf("fresh organism should simulate after force init: %v", err)
	}
}

// The requested -interval is clamped to the immutable config's tick_cap_per_sec
// so the run loop never processes more ticks per second than the cap allows.
func TestEffectiveIntervalHonorsTickCap(t *testing.T) {
	cfg := config.Default() // tick_cap_per_sec = 2 -> minimum 500ms
	if got := effectiveInterval(cfg, 10*time.Millisecond); got != 500*time.Millisecond {
		t.Fatalf("10ms interval must coalesce to the 500ms tick cap, got %s", got)
	}
	if got := effectiveInterval(cfg, time.Second); got != time.Second {
		t.Fatalf("1s interval must be preserved, got %s", got)
	}
	if got := effectiveInterval(cfg, 0); got != 500*time.Millisecond {
		t.Fatalf("zero interval must default to 500ms, got %s", got)
	}
}

// A torn first record is cut before any valid Genesis exists; init must record
// the sanctioned cut right after the fresh Genesis.
func TestTornFirstRecordLoggedAfterGenesis(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	torn := []byte(`{"seq":1,"type":"Tick","payload":{"ts":1`)
	if err := os.WriteFile(eventsPath(state), torn, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 || recs[0].Kind != "Genesis" || recs[1].Kind != "LogTruncated" {
		t.Fatalf("expected Genesis + LogTruncated after a torn first record, got %v", recs)
	}
	if st := foldLog(t, state); st.LogTruncations != 1 {
		t.Fatalf("expected LogTruncations=1, got %d", st.LogTruncations)
	}
}

// A torn tail cut during Open must be logged even when a later boot check fails
// (here: config-hash mismatch), so the cut is part of the valid history.
func TestTornTailCutLoggedBeforeConfigError(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o755); err != nil {
		t.Fatal(err)
	}
	s, _, err := store.Open(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AppendGroup([]core.Event{
		core.Genesis{OrganismID: "bad-config", ConfigHash: "mismatch"},
		core.Tick{Ts: 1, Dt: 1},
	}, nil, true); err != nil {
		t.Fatal(err)
	}
	s.Close()
	raw, err := os.ReadFile(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	torn := []byte(`{"seq":3,"type":"Tick","payload":{"ts":2`)
	if err := os.WriteFile(eventsPath(state), append(raw, torn...), 0o644); err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(filepath.Join(state, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	p := &paths{dir: state, world: filepath.Join(dir, "world")}
	_, _, _, _, werr := loadWrite(p)
	if werr == nil || !strings.Contains(werr.Error(), "config hash mismatch") {
		t.Fatalf("expected config hash mismatch error, got %v", werr)
	}
	recs, err := store.ReadSequenced(eventsPath(state))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) == 0 || recs[len(recs)-1].Kind != "LogTruncated" {
		t.Fatalf("torn-tail cut must be logged before the config error; recs=%v", recs)
	}
}

// Flag-level parse errors (unknown flag, bad value) must be usage errors (exit 2
// with the triad), and -h must be a clean help sentinel (exit 0), not raw flag text.
func TestFlagParseErrorsAndHelp(t *testing.T) {
	cases := []struct {
		name string
		fn   func([]string) error
		args []string
	}{
		{"run unknown flag", doRun, []string{"--bogus"}},
		{"run bad value", doRun, []string{"-ticks", "abc"}},
		{"simulate unknown flag", doSimulate, []string{"--bogus"}},
		{"init unknown flag", doInit, []string{"--bogus"}},
	}
	for _, tc := range cases {
		err := tc.fn(tc.args)
		if err == nil {
			t.Errorf("%s: expected an error", tc.name)
			continue
		}
		var ue usageError
		if !errors.As(err, &ue) {
			t.Errorf("%s: expected usageError, got %T %v", tc.name, err, err)
		}
	}
	if err := doRun([]string{"-h"}); !errors.Is(err, errHelp) {
		t.Fatalf("run -h must return errHelp, got %v", err)
	}
}

// Flag/argument validation failures are usage errors (exit 2 in main), never the
// generic runtime failure path (exit 1).
func TestCLIValidationReturnsUsageError(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", state, "-world", world}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		fn   func([]string) error
		args []string
	}{
		{"tail negative", doTail, []string{"-dir", state, "-n", "-5"}},
		{"tail over cap", doTail, []string{"-dir", state, "-n", "10001"}},
		{"simulate negative n", doSimulate, []string{"-dir", state, "-world", world, "-n", "-3"}},
		{"simulate zero dt", doSimulate, []string{"-dir", state, "-world", world, "-dt", "0"}},
		{"simulate dt overflow", doSimulate, []string{"-dir", state, "-world", world, "-dt", "9000000000000000"}},
		{"run negative ticks", doRun, []string{"-dir", state, "-world", world, "-ticks", "-1"}},
		{"corpse cancel ticks", doCorpseCheck, []string{"-dir", state, "-ticks", "0"}},
		{"corpse novel negative", doCorpseCheck, []string{"-dir", state, "-novel-every", "-1"}},
		{"stray positional", doStatus, []string{"-dir", state, "extra"}},
	}
	for _, tc := range cases {
		err := tc.fn(tc.args)
		if err == nil {
			t.Errorf("%s: expected an error", tc.name)
			continue
		}
		var ue usageError
		if !errors.As(err, &ue) {
			t.Errorf("%s: expected usageError, got %T %v", tc.name, err, err)
		}
	}
}
