//go:build sandbox

package sandbox_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/run"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/perceive"
	"buddy/internal/shell/store"
	"buddy/internal/shell/think"
)

var buddyBin string

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, statErr := os.Stat(filepath.Join(dir, "go.mod")); statErr == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("go.mod not found above %s", dir)
		}
		dir = parent
	}
}

func TestMain(m *testing.M) {
	repo, err := findRepoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "sandbox:", err)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp("", "buddy-sandbox-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "sandbox:", err)
		os.Exit(1)
	}
	bin := filepath.Join(tmp, "buddy")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command("go", "build", "-o", bin, "./cmd/buddy")
	build.Dir = repo
	build.Stdout = os.Stdout
	build.Stderr = os.Stderr
	if err := build.Run(); err != nil {
		_ = os.RemoveAll(tmp)
		fmt.Fprintln(os.Stderr, "sandbox: build buddy:", err)
		os.Exit(1)
	}
	buddyBin = bin
	code := m.Run()
	_ = os.RemoveAll(tmp)
	os.Exit(code)
}

type cliResult struct {
	stdout string
	stderr string
	code   int
}

func runCLI(t *testing.T, dir string, args ...string) cliResult {
	t.Helper()
	cmd := exec.Command(buddyBin, args...)
	cmd.Dir = dir
	env := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "BUDDY_LLM_") {
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = env
	var out, errOut bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("run %v: %v", args, err)
		}
	}
	return cliResult{stdout: out.String(), stderr: errOut.String(), code: code}
}

func mustCLI(t *testing.T, dir string, wantCode int, args ...string) cliResult {
	t.Helper()
	res := runCLI(t, dir, args...)
	if res.code != wantCode {
		t.Fatalf("buddy %v exit=%d want=%d\nstdout:\n%s\nstderr:\n%s", args, res.code, wantCode, res.stdout, res.stderr)
	}
	return res
}

func readEvents(t *testing.T, stateDir string) ([]store.Sequenced, []core.Event) {
	t.Helper()
	recs, err := store.ReadAllSequenced(stateDir)
	if err != nil {
		t.Fatalf("read events: %v", err)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, rec := range recs {
		evs = append(evs, rec.Event)
	}
	return recs, evs
}

func reduceEvents(t *testing.T, cfg config.Config, evs []core.Event) core.State {
	t.Helper()
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	return st
}

func TestSandboxCLIGoldenAndOperatorSurface(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	world := filepath.Join(root, "world")

	initRes := mustCLI(t, root, 0, "init", "-dir", state, "-world", world)
	if !strings.Contains(initRes.stdout, "initialized organism") {
		t.Fatalf("init output did not confirm organism: %q", initRes.stdout)
	}
	inboxText := []byte("a small hello for buddy\n")
	if err := os.WriteFile(filepath.Join(world, "inbox", "hello.txt"), inboxText, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(inboxText)
	shortHash := hex.EncodeToString(sum[:])[:12]
	mustCLI(t, root, 0, "goal", "-dir", state, "-world", world, "-add", "keep sandbox observations", "-id", "sandbox-goal")
	mustCLI(t, root, 0, "memory", "-dir", state, "-world", world, "-add", "sandbox sentinel memory", "-id", "sandbox-memory")

	sim := mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "8000", "-dt", "500")
	var summary map[string]any
	if err := json.Unmarshal([]byte(sim.stdout), &summary); err != nil {
		t.Fatalf("simulate output is not JSON: %v\n%s", err, sim.stdout)
	}
	entries, err := os.ReadDir(filepath.Join(world, "journal"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("golden path produced no journal file")
	}
	foundInboxNotice := false
	for _, entry := range entries {
		b, err := os.ReadFile(filepath.Join(world, "journal", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "| noticed "+shortHash+" |") {
			foundInboxNotice = true
			break
		}
	}
	if !foundInboxNotice {
		t.Fatalf("golden path never journalled the inbox stimulus %s", shortHash)
	}
	t.Logf("golden simulate: journals=%d sleeps=%v lived_s=%v seq=%v inbox_notice=%s",
		len(entries), summary["sleeps"], summary["lived_s"], summary["seq"], shortHash)

	status := mustCLI(t, root, 0, "status", "-dir", state, "-world", world)
	if !strings.Contains(status.stdout, "liveness = ") {
		t.Fatalf("status missing human liveness signal:\n%s", status.stdout)
	}
	self := mustCLI(t, root, 0, "self", "-dir", state, "-world", world)
	if !strings.Contains(self.stdout, "Buddy") {
		t.Fatalf("self output missing identity:\n%s", self.stdout)
	}
	narr := mustCLI(t, root, 0, "narrative", "-dir", state, "-world", world)
	if strings.TrimSpace(narr.stdout) == "" {
		t.Fatal("narrative output is empty")
	}
	tail := mustCLI(t, root, 0, "tail", "-dir", state, "-world", world, "-n", "5")
	if len(strings.Split(strings.TrimSpace(tail.stdout), "\n")) != 5 {
		t.Fatalf("tail -n 5 returned unexpected line count:\n%s", tail.stdout)
	}
	recall := mustCLI(t, root, 0, "recall", "-dir", state, "-world", world, "-q", "sandbox", "-n", "5")
	if !strings.Contains(recall.stdout, "sandbox") {
		t.Fatalf("recall did not find operator goal/memory:\n%s", recall.stdout)
	}
	cc := mustCLI(t, root, 0, "corpse-check", "-log", "-dir", state, "-world", world)
	if !strings.Contains(cc.stdout, "ALIVE") {
		t.Fatalf("real-log corpse-check did not report ALIVE:\n%s", cc.stdout)
	}
	t.Logf("operator surfaces: status=%q narrative_bytes=%d recall_hits=%d corpse=%q",
		strings.SplitN(strings.TrimSpace(status.stdout), "\n", 2)[0], len(narr.stdout),
		len(strings.Split(strings.TrimSpace(recall.stdout), "\n")), strings.TrimSpace(cc.stdout))

	bad := runCLI(t, root, "recall", "-dir", state, "-world", world, "-n", "0")
	if bad.code != 2 || !strings.Contains(bad.stderr, "Why:") || !strings.Contains(bad.stderr, "Fix:") {
		t.Fatalf("hostile usage input did not yield exit 2 + remediation triad: code=%d stderr=%q", bad.code, bad.stderr)
	}
	t.Logf("hostile input: exit=%d stderr=%q", bad.code, strings.TrimSpace(bad.stderr))
}

func TestSandboxHaltResumeCLI(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	world := filepath.Join(root, "world")
	mustCLI(t, root, 0, "init", "-dir", state, "-world", world)

	big := filepath.Join(world, "inbox", "oversize.txt")
	cfg := config.Default()
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), int(cfg.MaxBytesPerFile)+1), 0o644); err != nil {
		t.Fatal(err)
	}
	halt := runCLI(t, root, "simulate", "-dir", state, "-world", world, "-n", "1", "-dt", "500")
	if halt.code != 1 {
		t.Fatalf("oversize input should halt with exit 1, got %d\nstdout:\n%s\nstderr:\n%s", halt.code, halt.stdout, halt.stderr)
	}
	if _, err := os.Stat(filepath.Join(world, "quarantine", "oversize.txt")); err != nil {
		t.Fatalf("oversize input was not quarantined: %v", err)
	}
	if _, err := os.Stat(big); !os.IsNotExist(err) {
		t.Fatalf("oversize input remained in inbox: %v", err)
	}
	_, evs := readEvents(t, state)
	st := reduceEvents(t, cfg, evs)
	if st.Mode != core.ModeHalt {
		t.Fatalf("state mode after caps breach = %v, want Halt", st.Mode)
	}
	again := runCLI(t, root, "simulate", "-dir", state, "-world", world, "-n", "1", "-dt", "500")
	if again.code == 0 || !strings.Contains(again.stderr, "halted") {
		t.Fatalf("simulate on halted organism should fail mentioning halt: code=%d stderr=%q", again.code, again.stderr)
	}
	res := mustCLI(t, root, 0, "resume", "-dir", state, "-world", world)
	if !strings.Contains(res.stdout, "resumed") {
		t.Fatalf("resume did not confirm: %q", res.stdout)
	}
	_, evs = readEvents(t, state)
	st = reduceEvents(t, cfg, evs)
	if st.Mode != core.ModeAwake {
		t.Fatalf("state mode after resume = %v, want Awake", st.Mode)
	}
	sim := mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "200", "-dt", "500")
	if !strings.Contains(sim.stdout, `"mode": 0`) {
		t.Fatalf("post-resume simulation did not report Awake:\n%s", sim.stdout)
	}
	noop := mustCLI(t, root, 0, "resume", "-dir", state, "-world", world)
	if !strings.Contains(noop.stdout, "not halted") {
		t.Fatalf("second resume should be a no-op: %q", noop.stdout)
	}
	t.Logf("halt/resume: quarantine present, mode Halt -> Awake, post-resume simulate ok")
}

type sandboxEnv struct {
	t        *testing.T
	root     string
	world    string
	stateDir string
	cfg      config.Config
	store    *store.Store
	sess     *session.Session
	clk      *clock.Fake
	r        *run.Runner
}

func newSandboxEnv(t *testing.T, cfg config.Config) *sandboxEnv {
	t.Helper()
	root := t.TempDir()
	world := filepath.Join(root, "world")
	for _, d := range []string{"inbox", "notes", "journal", "quarantine", filepath.Join("social", "inbox"), filepath.Join("social", "outbox")} {
		if err := os.MkdirAll(filepath.Join(world, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(root, "state")
	s, _, err := store.Open(filepath.Join(stateDir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	g := core.Genesis{OrganismID: "sandbox-explorer", SoftIdentity: "curious"}
	if err := s.AppendGroup([]core.Event{g}, nil, true); err != nil {
		t.Fatal(err)
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{g})
	sess := session.New(cfg, st)
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	r := run.New(cfg, sess, s, world, clk)
	r.SetInterval(500 * time.Millisecond)
	e := &sandboxEnv{t: t, root: root, world: world, stateDir: stateDir, cfg: cfg, store: s, sess: sess, clk: clk, r: r}
	t.Cleanup(func() {
		if e.store != nil {
			_ = e.store.Close()
		}
	})
	return e
}

func (e *sandboxEnv) tick(n int, dt time.Duration) {
	e.t.Helper()
	for i := 0; i < n; i++ {
		if err := e.r.Tick(e.clk.Now()); err != nil {
			e.t.Fatalf("tick %d: %v", i, err)
		}
		e.clk.Advance(dt)
	}
}

func (e *sandboxEnv) closeStore() {
	e.t.Helper()
	if e.store == nil {
		return
	}
	if err := e.store.Sync(); err != nil {
		e.t.Fatal(err)
	}
	if err := e.store.Close(); err != nil {
		e.t.Fatal(err)
	}
	e.store = nil
}

func TestSandboxRotationRestartContinuity(t *testing.T) {
	cfg := config.Default()
	cfg.SnapshotRecords = 25
	cfg.ArchiveKeep = 2
	e := newSandboxEnv(t, cfg)
	e.tick(600, 500*time.Millisecond)
	live := e.sess.St.Clone()
	archives, err := store.ListArchives(e.stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(archives) != 2 {
		t.Fatalf("archive_keep=2 should retain 2 archives, got %d", len(archives))
	}
	e.closeStore()

	loaded, err := store.LoadRead(e.stateDir)
	if err != nil {
		t.Fatalf("LoadRead after rotation: %v", err)
	}
	if loaded.Snapshot == nil {
		t.Fatal("LoadRead did not load snapshot after rotation")
	}
	folded, _, _ := core.Reduce(cfg, loaded.Snapshot.State, loaded.Events)
	if !reflect.DeepEqual(folded, live) {
		t.Fatal("snapshot+tail replay diverged from live state")
	}
	t.Logf("rotation: archives=%d snapshot_seq=%d last_seq=%d journals=%d sleeps=%d",
		len(archives), loaded.Snapshot.Seq, loaded.LastSeq, len(live.JournalRefs), live.SleepCount)

	loadedW, s2, err := store.LoadWrite(e.stateDir)
	if err != nil {
		t.Fatalf("LoadWrite after rotation: %v", err)
	}
	if loadedW.LastSeq != loaded.LastSeq {
		t.Fatalf("LoadWrite last seq %d != LoadRead %d", loadedW.LastSeq, loaded.LastSeq)
	}
	st2, _, _ := core.Reduce(cfg, loadedW.Snapshot.State, loadedW.Events)
	sess2 := session.New(cfg, st2)
	fake2 := clock.NewFake(e.clk.Now())
	r2 := run.New(cfg, sess2, s2, e.world, fake2)
	r2.SetInterval(500 * time.Millisecond)
	for i := 0; i < 150; i++ {
		if err := r2.Tick(fake2.Now()); err != nil {
			t.Fatalf("post-restart tick %d: %v", i, err)
		}
		fake2.Advance(500 * time.Millisecond)
	}
	live2 := sess2.St.Clone()
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
	loaded2, err := store.LoadRead(e.stateDir)
	if err != nil {
		t.Fatalf("LoadRead after restart: %v", err)
	}
	folded2, _, _ := core.Reduce(cfg, loaded2.Snapshot.State, loaded2.Events)
	if !reflect.DeepEqual(folded2, live2) {
		t.Fatal("post-restart snapshot+tail replay diverged from live state")
	}
	if loaded2.LastSeq <= loaded.LastSeq {
		t.Fatalf("restart did not advance log: %d <= %d", loaded2.LastSeq, loaded.LastSeq)
	}
	t.Logf("restart: seq %d -> %d, replayed state matches live", loaded.LastSeq, loaded2.LastSeq)
}

func TestSandboxConfinementAndInputClassification(t *testing.T) {
	cfg := config.Default()
	e := newSandboxEnv(t, cfg)
	outside := filepath.Join(t.TempDir(), "outside-secret.txt")
	if err := os.WriteFile(outside, []byte("password=outside-secret-value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	hard := filepath.Join(e.world, "inbox", "hardlink.txt")
	hardMade := false
	if err := os.Link(outside, hard); err == nil {
		hardMade = true
	} else {
		t.Logf("confinement: hard links unavailable in temp dir: %v", err)
	}
	link := filepath.Join(e.world, "inbox", "symlink.txt")
	symlinkMade := false
	if err := os.Symlink(outside, link); err == nil {
		symlinkMade = true
	} else {
		t.Logf("confinement: symlink creation unavailable: %v", err)
	}
	if !hardMade && !symlinkMade {
		t.Skip("host cannot create hard links or symlinks; confinement link refusal is covered by unit/runtime checks")
	}
	if err := os.WriteFile(filepath.Join(e.world, "inbox", "sensitive.txt"), []byte("contact ops@example.com with password=hunter2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(e.world, cfg)
	evs := p.Sense()
	var got []core.Perceived
	for _, ev := range evs {
		switch x := ev.(type) {
		case core.Perceived:
			got = append(got, x)
		case core.Halted:
			t.Fatalf("confinement scenario unexpectedly halted: %+v", x)
		}
	}
	if len(got) != 1 {
		t.Fatalf("expected exactly one perceived regular file (links refused), got %d: %+v", len(got), got)
	}
	if got[0].Classification != "sensitive_unclassified" {
		t.Fatalf("sensitive content classification = %q, want sensitive_unclassified", got[0].Classification)
	}
	e.tick(3, 500*time.Millisecond)
	rawLog, err := os.ReadFile(filepath.Join(e.stateDir, "events.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"hunter2", "ops@example.com", "outside-secret-value"} {
		if strings.Contains(string(rawLog), secret) {
			t.Fatalf("secret %q leaked into event log", secret)
		}
	}
	t.Logf("confinement: hardlink=%v symlink=%v, sensitive class=%s, perceived_count=%d, log free of raw test secrets",
		hardMade, symlinkMade, got[0].Classification, len(got))
}

type fakeThinker struct {
	mu    sync.Mutex
	calls int
	fn    func(context.Context, []byte) think.Result
}

func (f *fakeThinker) Think(ctx context.Context, prompt []byte) think.Result {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	return f.fn(ctx, prompt)
}

func llmConfig() config.Config {
	cfg := config.Default()
	cfg.LLMEnabled = true
	cfg.LLMThinkEveryS = 10
	cfg.LLMTimeoutMs = 1000
	return cfg
}

func TestSandboxLLMAdvisoryParityAndFailureIsolation(t *testing.T) {
	offCfg := config.Default()
	onCfg := llmConfig()

	off := newSandboxEnv(t, offCfg)
	on := newSandboxEnv(t, onCfg)
	thinker := &fakeThinker{fn: func(_ context.Context, prompt []byte) think.Result {
		return think.Result{
			OK:             true,
			Recommendation: core.LLMRecommendationSelf,
			Confidence:     0.75,
			Reason:         core.LLMReasonIdleAlignment,
			Model:          "sandbox-model",
			PromptSHA256:   think.PromptDigest(prompt),
			InputTokens:    10,
			OutputTokens:   4,
			DurationMs:     5,
		}
	}}
	on.r.SetThinker(thinker)
	off.tick(300, 500*time.Millisecond)
	on.tick(300, 500*time.Millisecond)
	if err := on.r.SettleAsync(on.clk.Now()); err != nil {
		t.Fatalf("settle async: %v", err)
	}
	if on.sess.St.Mode != off.sess.St.Mode ||
		on.sess.St.TickCount != off.sess.St.TickCount ||
		on.sess.St.SleepCount != off.sess.St.SleepCount ||
		on.sess.St.JournalCount != off.sess.St.JournalCount ||
		on.sess.St.LastAction != off.sess.St.LastAction {
		t.Fatalf("LLM advice changed behavior: off=%+v on=%+v", off.sess.St, on.sess.St)
	}
	if on.sess.St.LLM == nil || on.sess.St.LLM.Completed == 0 || on.sess.St.LLM.Pending {
		t.Fatalf("LLM state not settled after advisory run: %+v", on.sess.St.LLM)
	}
	if thinker.calls == 0 {
		t.Fatal("fake thinker was never called")
	}
	t.Logf("LLM parity: calls=%d completed=%d actions_match=%v", thinker.calls, on.sess.St.LLM.Completed, true)

	failCfg := llmConfig()
	fail := newSandboxEnv(t, failCfg)
	failThinker := &fakeThinker{fn: func(context.Context, []byte) think.Result {
		return think.Result{OK: false, Failure: core.LLMFailureTimeout}
	}}
	fail.r.SetThinker(failThinker)
	fail.tick(120, 500*time.Millisecond)
	if err := fail.r.SettleAsync(fail.clk.Now()); err != nil {
		t.Fatalf("settle fail scenario: %v", err)
	}
	if fail.sess.St.Mode != core.ModeAwake || fail.sess.St.DegLevel != 0 {
		t.Fatalf("LLM failure halted/degraded organism: mode=%v deg=%d", fail.sess.St.Mode, fail.sess.St.DegLevel)
	}
	if fail.sess.St.LLM == nil || fail.sess.St.LLM.Pending || fail.sess.St.LLM.Requests != fail.sess.St.LLM.Failed {
		t.Fatalf("LLM failure state inconsistent: %+v", fail.sess.St.LLM)
	}
	_, evs := readEvents(t, fail.stateDir)
	failed := 0
	for _, ev := range evs {
		if _, ok := ev.(core.ThinkFailed); ok {
			failed++
		}
	}
	if failed != int(fail.sess.St.LLM.Failed) {
		t.Fatalf("ThinkFailed records=%d, folded Failed=%d", failed, fail.sess.St.LLM.Failed)
	}
	if failed < 3 || failed > 7 {
		t.Fatalf("failure isolation violated cadence bounds: failed=%d in 60 simulated seconds", failed)
	}
	t.Logf("LLM failure isolation: ThinkFailed=%d requests=%d deg=0 mode=Awake", failed, fail.sess.St.LLM.Requests)

	recoverCfg := llmConfig()
	rec := newSandboxEnv(t, recoverCfg)
	var recoverCalls atomic.Int32
	recoverThinker := &fakeThinker{fn: func(_ context.Context, prompt []byte) think.Result {
		if recoverCalls.Add(1) <= 5 {
			return think.Result{OK: false, Failure: core.LLMFailureTimeout}
		}
		return think.Result{
			OK:             true,
			Recommendation: core.LLMRecommendationSelf,
			Confidence:     0.75,
			Reason:         core.LLMReasonIdleAlignment,
			Model:          "sandbox-model",
			PromptSHA256:   think.PromptDigest(prompt),
			InputTokens:    10,
			OutputTokens:   4,
			DurationMs:     5,
		}
	}}
	rec.r.SetThinker(recoverThinker)
	rec.tick(180, 500*time.Millisecond)
	if err := rec.r.SettleAsync(rec.clk.Now()); err != nil {
		t.Fatalf("settle recovery scenario: %v", err)
	}
	if rec.sess.St.Mode != core.ModeAwake || rec.sess.St.DegLevel != 0 {
		t.Fatalf("LLM recovery scenario halted/degraded: mode=%v deg=%d", rec.sess.St.Mode, rec.sess.St.DegLevel)
	}
	if rec.sess.St.LLM == nil || rec.sess.St.LLM.Pending ||
		rec.sess.St.LLM.Failed < 1 || rec.sess.St.LLM.Completed < 1 {
		t.Fatalf("LLM recovery state unexpected: %+v", rec.sess.St.LLM)
	}
	t.Logf("LLM recovery: failed=%d completed=%d requests=%d mode=Awake",
		rec.sess.St.LLM.Failed, rec.sess.St.LLM.Completed, rec.sess.St.LLM.Requests)
}

func TestSandboxHabitatLoopCLI(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	world := filepath.Join(root, "world")
	mustCLI(t, root, 0, "init", "-dir", state, "-world", world, "-habitat")

	refused := runCLI(t, root, "init", "-dir", state, "-world", world, "-habitat")
	if refused.code == 0 || !strings.Contains(refused.stderr, "already initialized") || !strings.Contains(refused.stderr, "--force") {
		t.Fatalf("init -habitat on existing organism should refuse with --force hint: code=%d stderr=%q", refused.code, refused.stderr)
	}

	sim := mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "1500", "-dt", "500")
	var summary map[string]any
	if err := json.Unmarshal([]byte(sim.stdout), &summary); err != nil {
		t.Fatalf("habitat simulate output is not JSON: %v\n%s", err, sim.stdout)
	}
	habSummary, ok := summary["habitat"].(map[string]any)
	if !ok {
		t.Fatalf("habitat simulate summary missing habitat: %v", summary)
	}
	for _, key := range []string{"moves", "forages", "eats"} {
		v, ok := habSummary[key].(float64)
		if !ok || v < 1 {
			t.Fatalf("habitat summary %s = %v, want positive", key, habSummary[key])
		}
	}
	if hunger, ok := habSummary["hunger"].(float64); !ok || hunger < 0 || hunger > 1 {
		t.Fatalf("habitat summary hunger = %v", habSummary["hunger"])
	}

	recs, evs := readEvents(t, state)
	habEvents := 0
	for _, ev := range evs {
		if _, ok := ev.(core.HabitatAction); ok {
			habEvents++
		}
	}
	if habEvents == 0 {
		t.Fatalf("habitat simulate wrote no HabitatAction records (%d events)", len(recs))
	}
	cfg := config.Default()
	cfg.HabitatEnabled = true
	st := reduceEvents(t, cfg, evs)
	if st.Habitat == nil || !habitat.Valid(*st.Habitat) {
		t.Fatalf("replayed habitat state invalid: %+v", st.Habitat)
	}
	if st.Habitat.Moves+st.Habitat.Forages+st.Habitat.Eats != uint64(habEvents) {
		t.Fatalf("habitat counters %+v do not match %d action events", st.Habitat, habEvents)
	}

	status := mustCLI(t, root, 0, "status", "-dir", state, "-world", world)
	if !strings.Contains(status.stdout, "habitat = place=") || !strings.Contains(status.stdout, `"habitat"`) {
		t.Fatalf("status missing habitat state:\n%s", status.stdout)
	}
	self := mustCLI(t, root, 0, "self", "-dir", state, "-world", world)
	if !strings.Contains(self.stdout, "habitat: place=") {
		t.Fatalf("self missing habitat summary:\n%s", self.stdout)
	}
	narr := mustCLI(t, root, 0, "narrative", "-dir", state, "-world", world)
	if !strings.Contains(narr.stdout, "habitat action") {
		t.Fatalf("narrative missing habitat claim:\n%s", narr.stdout)
	}
	t.Logf("habitat: actions=%d moves=%d forages=%d eats=%d place=%v hunger=%v",
		habEvents, st.Habitat.Moves, st.Habitat.Forages, st.Habitat.Eats, habSummary["place"], habSummary["hunger"])
}

func TestSandboxCorruptionRecoveryCLI(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	world := filepath.Join(root, "world")
	mustCLI(t, root, 0, "init", "-dir", state, "-world", world)
	mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "500", "-dt", "500")
	beforeRecs, err := store.ReadAllSequenced(state)
	if err != nil {
		t.Fatal(err)
	}

	snapPath := store.SnapshotPath(state)
	if err := os.WriteFile(snapPath, []byte("{not-valid-json"), 0o644); err != nil {
		t.Fatal(err)
	}
	torn := `{"seq":999999,"kind":"Tick","hash":"deadbeef"`
	logPath := filepath.Join(state, "events.log")
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(torn); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	sim := mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "30", "-dt", "500")
	if !strings.Contains(sim.stdout, `"ticks": 30`) {
		t.Fatalf("recovery simulate output unexpected:\n%s", sim.stdout)
	}
	matches, err := filepath.Glob(snapPath + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("corrupt snapshot quarantine files = %v, want exactly one", matches)
	}
	tail := mustCLI(t, root, 0, "tail", "-dir", state, "-world", world, "-n", "80")
	if !strings.Contains(tail.stdout, "LogTruncated") {
		t.Fatalf("tail does not show LogTruncated after torn tail recovery:\n%s", tail.stdout)
	}
	status := mustCLI(t, root, 0, "status", "-dir", state, "-world", world)
	if status.code != 0 || !strings.Contains(status.stdout, "liveness = ") {
		t.Fatalf("status after corruption recovery failed:\n%s\n%s", status.stdout, status.stderr)
	}
	recs, evs := readEvents(t, state)
	cfg := config.Default()
	st := reduceEvents(t, cfg, evs)
	if st.Mode != core.ModeAwake {
		t.Fatalf("recovered mode = %v, want Awake", st.Mode)
	}
	var logTruncated *core.LogTruncated
	for _, ev := range evs {
		if lt, ok := ev.(core.LogTruncated); ok {
			copy := lt
			logTruncated = &copy
		}
	}
	if logTruncated == nil {
		t.Fatal("LogTruncated event missing from recovered history")
	}
	if logTruncated.BytesRemoved != int64(len(torn)) {
		t.Fatalf("LogTruncated bytes_removed = %d, want exactly %d", logTruncated.BytesRemoved, len(torn))
	}
	if len(recs) <= len(beforeRecs) {
		t.Fatalf("recovery lost pre-corruption history: before=%d after=%d", len(beforeRecs), len(recs))
	}
	for i, before := range beforeRecs {
		got := recs[i]
		if got.Seq != before.Seq || got.Kind != before.Kind || !reflect.DeepEqual(got.Event, before.Event) {
			t.Fatalf("pre-corruption record %d changed after recovery: before=%+v after=%+v", i, before, got)
		}
	}
	t.Logf("corruption recovery: snapshot quarantined, torn tail bytes=%d/%d, preserved_prefix=%d, records=%d, mode=Awake",
		logTruncated.BytesRemoved, len(torn), len(beforeRecs), len(recs))
}

func TestSandboxLockContentionAndStaleRecovery(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	world := filepath.Join(root, "world")
	mustCLI(t, root, 0, "init", "-dir", state, "-world", world)

	lockPath := filepath.Join(state, "lock")
	held, err := store.AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("acquire lock: %v", err)
	}
	st := mustCLI(t, root, 0, "status", "-dir", state, "-world", world)
	if st.code != 0 {
		t.Fatalf("read-only status should work while writer lock held:\n%s\n%s", st.stdout, st.stderr)
	}
	contended := runCLI(t, root, "simulate", "-dir", state, "-world", world, "-n", "1", "-dt", "500")
	if contended.code == 0 || !strings.Contains(contended.stderr, "already running") {
		_ = held.Release()
		t.Fatalf("second writer should fail on held lock: code=%d stderr=%q", contended.code, contended.stderr)
	}
	if err := held.Release(); err != nil {
		t.Fatalf("release lock: %v", err)
	}
	if _, err := os.Stat(lockPath); !os.IsNotExist(err) {
		t.Fatalf("lock file remained after release: %v", err)
	}

	if err := os.WriteFile(lockPath, []byte("v1:99999999\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reclaimed, err := store.AcquireLock(lockPath)
	if err != nil {
		t.Fatalf("stale dead-pid lock was not reclaimed: %v", err)
	}
	if err := reclaimed.Release(); err != nil {
		t.Fatalf("release reclaimed lock: %v", err)
	}
	sim := mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "5", "-dt", "500")
	if !strings.Contains(sim.stdout, `"ticks": 5`) {
		t.Fatalf("simulate after stale lock recovery unexpected:\n%s", sim.stdout)
	}
	t.Logf("lock behavior: read-only status concurrent, writer contention blocked, stale dead-pid lock reclaimed")
}

func TestSandboxWorkspaceAdapterCLI(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	world := filepath.Join(root, "world")
	mustCLI(t, root, 0, "init", "-dir", state, "-world", world, "-world-adapter", "workspace")

	refused := runCLI(t, root, "init", "-dir", state, "-world", world, "-world-adapter", "workspace")
	if refused.code == 0 || !strings.Contains(refused.stderr, "already initialized") || !strings.Contains(refused.stderr, "--force") {
		t.Fatalf("repeat init -world-adapter on existing organism should refuse with --force hint: code=%d stderr=%q", refused.code, refused.stderr)
	}

	taskBytes := []byte(`{"schema":1,"id":"sandbox-task","ref":"authentic-ref"}`)
	if err := os.WriteFile(filepath.Join(world, "workspace", "inbox", "task.json"), taskBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(taskBytes)
	taskHash := hex.EncodeToString(sum[:])
	sim := mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "2", "-dt", "500")
	var summary map[string]any
	if err := json.Unmarshal([]byte(sim.stdout), &summary); err != nil {
		t.Fatalf("workspace simulate output is not JSON: %v\n%s", err, sim.stdout)
	}
	wsum, ok := summary["world"].(map[string]any)
	if !ok || wsum["adapter"] != "workspace" || wsum["submitted"].(float64) != 1 || wsum["pending"].(float64) != 1 {
		t.Fatalf("workspace simulate summary = %v", summary["world"])
	}

	entries, err := os.ReadDir(filepath.Join(world, "workspace", "requests"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("request artifacts = %v, %v", entries, err)
	}
	reqID := strings.TrimSuffix(entries[0].Name(), ".json")
	reqBody, err := os.ReadFile(filepath.Join(world, "workspace", "requests", entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(reqBody), "sandbox-task") || strings.Contains(string(reqBody), "authentic-ref") {
		t.Fatalf("untrusted task text leaked into outbound request: %s", reqBody)
	}
	var reqWire struct {
		Schema   int    `json:"schema"`
		Kind     string `json:"kind"`
		ID       string `json:"id"`
		TaskHash string `json:"task_hash"`
	}
	if err := json.Unmarshal(reqBody, &reqWire); err != nil {
		t.Fatalf("request artifact JSON: %v\n%s", err, reqBody)
	}
	if reqWire.Schema != 1 || reqWire.Kind != "workspace-request" || reqWire.ID != reqID || reqWire.TaskHash != taskHash {
		t.Fatalf("request artifact fields = %+v (want id=%s hash=%s)", reqWire, reqID, taskHash)
	}

	resultBytes := []byte(`{"schema":1,"request_id":"` + reqID + `","task_hash":"` + taskHash + `","ok":true,"code":"done"}`)
	if err := os.WriteFile(filepath.Join(world, "workspace", "results", "answer.json"), resultBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	mustCLI(t, root, 0, "simulate", "-dir", state, "-world", world, "-n", "1", "-dt", "500")

	status := mustCLI(t, root, 0, "status", "-dir", state, "-world", world)
	if !strings.Contains(status.stdout, "world = adapter=workspace pending=0 queued=0 submitted=1 results=1 ok=1 failed=0 last_code=done") ||
		!strings.Contains(status.stdout, `"world"`) {
		t.Fatalf("status missing folded world state:\n%s", status.stdout)
	}
	self := mustCLI(t, root, 0, "self", "-dir", state, "-world", world)
	if !strings.Contains(self.stdout, "world: adapter=workspace submitted=1 results=1 ok=1 failed=0 pending=0 queued=0 last_code=done") {
		t.Fatalf("self missing world summary:\n%s", self.stdout)
	}
	narr := mustCLI(t, root, 0, "narrative", "-dir", state, "-world", world)
	if !strings.Contains(narr.stdout, "workspace request(s)") || !strings.Contains(narr.stdout, "my last result code is done") {
		t.Fatalf("narrative missing world claim:\n%s", narr.stdout)
	}
	tail := mustCLI(t, root, 0, "tail", "-dir", state, "-world", world, "-n", "5")
	if !strings.Contains(tail.stdout, "WorldResult") {
		t.Fatalf("tail missing WorldResult:\n%s", tail.stdout)
	}

	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	recs, evs := readEvents(t, state)
	st := reduceEvents(t, cfg, evs)
	if st.World == nil || !core.ValidWorld(st.World) || st.World.Submitted != 1 || st.World.Results != 1 ||
		st.World.OK != 1 || st.World.LastResultCode != "done" || len(st.World.Pending) != 0 {
		t.Fatalf("replayed workspace state = %+v (%d records)", st.World, len(recs))
	}

	// Fail-closed: a protocol-invalid envelope is quarantined and halts caps.
	root2 := t.TempDir()
	state2 := filepath.Join(root2, "state")
	world2 := filepath.Join(root2, "world")
	mustCLI(t, root2, 0, "init", "-dir", state2, "-world", world2, "-world-adapter", "workspace")
	if err := os.WriteFile(filepath.Join(world2, "workspace", "inbox", "bad.json"), []byte(`{"schema":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	badSim := runCLI(t, root2, "simulate", "-dir", state2, "-world", world2, "-n", "1", "-dt", "500")
	if badSim.code == 0 || !strings.Contains(badSim.stderr, "halted: caps") {
		t.Fatalf("malformed workspace envelope should halt caps: code=%d stderr=%q stdout=%q", badSim.code, badSim.stderr, badSim.stdout)
	}
	if _, err := os.Stat(filepath.Join(world2, "workspace", "quarantine", "bad.json")); err != nil {
		t.Fatalf("malformed envelope not quarantined: %v", err)
	}
	t.Logf("workspace adapter: task -> request %s -> matched result done, replay valid, malformed envelope halted caps", reqID)
}

func TestSandboxLLMActionLoopSteersClosedActions(t *testing.T) {
	cfg := llmConfig()
	cfg.LLMActionLoop = true
	cfg.HabitatEnabled = true
	e := newSandboxEnv(t, cfg)
	var sawV2 atomic.Bool
	e.r.SetThinker(&fakeThinker{fn: func(_ context.Context, prompt []byte) think.Result {
		if strings.Contains(string(prompt), `"schema_version":3`) && strings.Contains(string(prompt), `"allowed_actions"`) {
			sawV2.Store(true)
		}
		return think.Result{
			OK:             true,
			Recommendation: core.LLMRecommendationMove,
			Confidence:     0.8,
			Reason:         core.LLMReasonHunger,
			Model:          "sandbox-model",
			PromptSHA256:   think.PromptDigestFor(think.SystemPromptActionLoop, prompt),
			InputTokens:    10,
			OutputTokens:   4,
			DurationMs:     5,
		}
	}})
	e.tick(120, 500*time.Millisecond)
	if err := e.r.SettleAsync(e.clk.Now()); err != nil {
		t.Fatalf("settle action loop: %v", err)
	}
	st := e.sess.St
	if !sawV2.Load() {
		t.Fatal("action-loop prompt was not schema 2")
	}
	if st.LLM == nil || st.LLM.Completed < 1 || st.LLM.Pending || st.LLM.PolicyApplied < 1 {
		t.Fatalf("action-loop LLM state unexpected: %+v", st.LLM)
	}
	if st.LLM.LastPolicyProposal != core.LLMRecommendationMove {
		t.Fatalf("last policy proposal = %q, want move", st.LLM.LastPolicyProposal)
	}
	e.closeStore()
	recs, evs := readEvents(t, e.stateDir)
	appliedMove := 0
	for _, ev := range evs {
		if d, ok := ev.(core.PolicyDecision); ok && d.Applied && d.Action == core.LLMRecommendationMove {
			appliedMove++
		}
	}
	if appliedMove < 1 {
		t.Fatalf("no applied move PolicyDecision in %d log records", len(recs))
	}
	replayed, _, _ := core.Reduce(e.cfg, core.NewState(), evs)
	if !reflect.DeepEqual(replayed, st) {
		t.Fatalf("action-loop replay mismatch:\nlive=%+v\nreplay=%+v", st.LLM, replayed.LLM)
	}
	t.Logf("action loop: applied_move=%d policy_applied=%d policy_rejected=%d habitat_moves=%d prompt_v2=%v",
		appliedMove, st.LLM.PolicyApplied, st.LLM.PolicyRejected, st.Habitat.Moves, sawV2.Load())
}

func TestSandboxHTTPWorldAdapterCLI(t *testing.T) {
	var mu sync.Mutex
	var postCount int
	tasksBody := `{"schema":1,"tasks":[{"schema":1,"id":"http-task-1","ref":"r1"}]}`
	resultsBody := `{"schema":1,"results":[]}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/tasks":
			_, _ = io.WriteString(w, tasksBody)
		case r.Method == http.MethodGet && r.URL.Path == "/results":
			mu.Lock()
			body := resultsBody
			mu.Unlock()
			_, _ = io.WriteString(w, body)
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/requests/"):
			raw, _ := io.ReadAll(r.Body)
			var wire struct {
				ID       string `json:"id"`
				TaskHash string `json:"task_hash"`
				Kind     string `json:"kind"`
			}
			if err := json.Unmarshal(raw, &wire); err != nil {
				t.Errorf("http request body: %v", err)
			}
			if wire.Kind != "http-request" || !core.ValidEffectID(wire.ID) || !core.ValidTaskHash(wire.TaskHash) {
				t.Errorf("bad http request body: %+v", wire)
			}
			if r.Header.Get("Idempotency-Key") != wire.ID {
				t.Errorf("Idempotency-Key = %q, want %q", r.Header.Get("Idempotency-Key"), wire.ID)
			}
			mu.Lock()
			postCount++
			resultsBody = `{"schema":1,"results":[{"schema":1,"request_id":"` + wire.ID + `","task_hash":"` + wire.TaskHash + `","ok":true,"code":"done"}]}`
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("BUDDY_WORLD_HTTP_URL", srv.URL)

	root := t.TempDir()
	state := filepath.Join(root, "state")
	world := filepath.Join(root, "world")
	mustCLI(t, root, 0, "init", "-dir", state, "-world", world, "-world-adapter", "http")
	if _, err := os.Stat(filepath.Join(world, "workspace")); !os.IsNotExist(err) {
		t.Fatalf("http init created workspace layout: %v", err)
	}
	// Live run: tick 1 senses the task and POSTs the request asynchronously;
	// tick 2 drains the completion and polls the result; tick 3 is quiet.
	runRes := runCLI(t, root, "run", "-dir", state, "-world", world, "-ticks", "3", "-interval", "80ms")
	if runRes.code != 0 {
		t.Fatalf("http world run exit=%d\nstdout:\n%s\nstderr:\n%s", runRes.code, runRes.stdout, runRes.stderr)
	}
	mu.Lock()
	count := postCount
	mu.Unlock()
	if count != 1 {
		t.Fatalf("http world POST count = %d, want 1\nstderr:\n%s", count, runRes.stderr)
	}
	status := mustCLI(t, root, 0, "status", "-dir", state, "-world", world)
	if !strings.Contains(status.stdout, "world = adapter=http pending=0 queued=0 submitted=1 results=1 ok=1 failed=0 last_code=done") {
		t.Fatalf("status missing folded http world state:\n%s", status.stdout)
	}
	self := mustCLI(t, root, 0, "self", "-dir", state, "-world", world)
	if !strings.Contains(self.stdout, "world: adapter=http submitted=1 results=1 ok=1 failed=0 pending=0 queued=0 last_code=done") {
		t.Fatalf("self missing http world summary:\n%s", self.stdout)
	}
	narr := mustCLI(t, root, 0, "narrative", "-dir", state, "-world", world)
	if !strings.Contains(narr.stdout, "I sent 1 http request(s) to the outside world and received 1 result(s) (1 ok, 0 failed)") {
		t.Fatalf("narrative missing http world claim:\n%s", narr.stdout)
	}
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterHTTP
	recs, evs := readEvents(t, state)
	st := reduceEvents(t, cfg, evs)
	if st.World == nil || !core.ValidWorld(st.World) || st.World.Submitted != 1 || st.World.Results != 1 ||
		st.World.OK != 1 || st.World.LastResultCode != "done" || len(st.World.Pending) != 0 {
		t.Fatalf("replayed http world state = %+v (%d records)", st.World, len(recs))
	}
	sawRemotePlan := false
	for _, ev := range evs {
		if p, ok := ev.(core.EffectPlanned); ok && p.Type == core.WorldEffectRequest && strings.HasPrefix(p.Path, "remote:http/e-") {
			sawRemotePlan = true
		}
	}
	if !sawRemotePlan {
		t.Fatal("log missing remote synthetic plan path")
	}
	t.Logf("http adapter: task -> async POST -> result done; replay valid; %d records", len(recs))
}
