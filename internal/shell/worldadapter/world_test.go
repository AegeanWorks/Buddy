package worldadapter_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/worldadapter"
)

func workspaceAdapter(t *testing.T, cfg config.Config, dir string) worldadapter.Adapter {
	t.Helper()
	a, err := worldadapter.ForConfig(cfg, dir)
	if err != nil || a == nil {
		t.Fatalf("ForConfig(workspace) = %v, %v", a, err)
	}
	if err := a.EnsureLayout(); err != nil {
		t.Fatalf("EnsureLayout: %v", err)
	}
	return a
}

func workspaceCfg() config.Config {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	return cfg
}

func shaHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestProtocolParseTaskStrict(t *testing.T) {
	good := []string{
		`{"schema":1,"id":"task-001"}`,
		`{"schema":1,"id":"A.b_c-9","ref":"alpha-1"}`,
		`{"schema":1,"id":"x","ref":""}`,
	}
	for _, raw := range good {
		task, err := worldadapter.ParseTask([]byte(raw))
		if err != nil {
			t.Fatalf("ParseTask(%s) error: %v", raw, err)
		}
		if task.ID == "" {
			t.Fatalf("ParseTask(%s) empty id", raw)
		}
	}
	bad := []string{
		``,
		`{not json`,
		`[]`,
		`{"schema":2,"id":"task-001"}`,
		`{"id":"task-001"}`,
		`{"schema":1}`,
		`{"schema":1,"id":""}`,
		`{"schema":1,"id":"-bad"}`,
		`{"schema":1,"id":"bad id"}`,
		`{"schema":1,"id":"../escape"}`,
		`{"schema":1,"id":"` + strings.Repeat("a", 65) + `"}`,
		`{"schema":1,"id":"ok","ref":"bad ref"}`,
		`{"schema":1,"id":"ok","ref":"` + strings.Repeat("a", 129) + `"}`,
		`{"schema":1,"id":"ok","extra":true}`,
		`{"schema":1,"id":"ok"} {"schema":1,"id":"ok"}`,
		`{"schema":1,"id":"ok"` + strings.Repeat(" ", 70*1024) + `}`,
		`{"schema":1,"id":7}`,
		`{"schema":null,"id":"ok"}`,
	}
	for _, raw := range bad {
		if _, err := worldadapter.ParseTask([]byte(raw)); err == nil {
			t.Fatalf("ParseTask accepted invalid envelope: %.80q", raw)
		}
	}
}

func TestProtocolParseResultStrict(t *testing.T) {
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	raw := `{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"done"}`
	res, err := worldadapter.ParseResult([]byte(raw))
	if err != nil {
		t.Fatalf("ParseResult valid: %v", err)
	}
	want := core.WorldResult{RequestID: id, TaskHash: hash, OK: true, Code: "done"}
	if res != want {
		t.Fatalf("ParseResult = %+v, want %+v", res, want)
	}
	failed := `{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":false,"code":"busy"}`
	res, err = worldadapter.ParseResult([]byte(failed))
	if err != nil || res.OK || res.Code != "busy" {
		t.Fatalf("ParseResult failed = %+v, %v", res, err)
	}
	bad := []string{
		``,
		`{not json`,
		`{"schema":2,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"done"}`,
		`{"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"done"}`,
		`{"schema":1,"request_id":"bad","task_hash":"` + hash + `","ok":true,"code":"done"}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"short","ok":true,"code":"done"}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + strings.ToUpper(hash) + `","ok":true,"code":"done"}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","code":"done"}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":""}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"Done"}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"done","extra":1}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":true,"code":"done"} {}`,
		`{"schema":1,"request_id":"` + id + `","task_hash":"` + hash + `","ok":"yes","code":"done"}`,
	}
	for _, raw := range bad {
		if _, err := worldadapter.ParseResult([]byte(raw)); err == nil {
			t.Fatalf("ParseResult accepted invalid envelope: %.100q", raw)
		}
	}
}

func TestProtocolRenderRequest(t *testing.T) {
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	req := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: hash}
	body, err := worldadapter.RenderRequest(req, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil {
		t.Fatalf("RenderRequest: %v", err)
	}
	if !strings.HasSuffix(body, "\n") {
		t.Fatalf("request body not newline-terminated: %q", body)
	}
	var decoded struct {
		Schema   int    `json:"schema"`
		Kind     string `json:"kind"`
		ID       string `json:"id"`
		From     string `json:"from"`
		TaskHash string `json:"task_hash"`
		Ts       string `json:"ts"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("request body JSON: %v\n%s", err, body)
	}
	if decoded.Schema != 1 || decoded.Kind != "workspace-request" || decoded.ID != id ||
		decoded.From != "buddy-test" || decoded.TaskHash != hash || decoded.Ts != "2026-01-02T03:04:05Z" {
		t.Fatalf("request body fields = %+v", decoded)
	}
	again, err := worldadapter.RenderRequest(req, "buddy-test", "2026-01-02T03:04:05Z")
	if err != nil || again != body {
		t.Fatalf("RenderRequest not deterministic: %q vs %q (%v)", again, body, err)
	}

	cases := []struct {
		name string
		req  core.EffectRequested
		from string
		ts   string
	}{
		{"wrong type", core.EffectRequested{ID: id, Type: "write-journal", TaskHash: hash}, "buddy-test", "t"},
		{"bad id", core.EffectRequested{ID: "bad", Type: core.WorldEffectRequest, TaskHash: hash}, "buddy-test", "t"},
		{"bad hash", core.EffectRequested{ID: id, Type: core.WorldEffectRequest, TaskHash: "bad"}, "buddy-test", "t"},
		{"bad from", req, "bad from", "t"},
		{"empty ts", req, "buddy-test", ""},
		{"huge ts", req, "buddy-test", strings.Repeat("t", 41)},
	}
	for _, tc := range cases {
		if _, err := worldadapter.RenderRequest(tc.req, tc.from, tc.ts); err == nil {
			t.Fatalf("RenderRequest accepted invalid %s", tc.name)
		}
	}
}

func TestAdapterRegistryAndLayout(t *testing.T) {
	if !worldadapter.Known(config.WorldAdapterWorkspace) || worldadapter.Known("nope") {
		t.Fatal("registry Known mismatch")
	}
	dir := t.TempDir()
	if a, err := worldadapter.ForConfig(config.Default(), dir); a != nil || err != nil {
		t.Fatalf("disabled ForConfig = %v, %v", a, err)
	}
	if dirs := worldadapter.ArtifactDirsFor(config.Default()); dirs != nil {
		t.Fatalf("disabled ArtifactDirsFor = %v", dirs)
	}
	cfg := workspaceCfg()
	if dirs := worldadapter.ArtifactDirsFor(cfg); !reflect.DeepEqual(dirs, [][]string{{"workspace", "requests"}}) {
		t.Fatalf("ArtifactDirsFor = %v", dirs)
	}
	if err := worldadapter.EnsureLayoutFor(cfg, dir); err != nil {
		t.Fatalf("EnsureLayoutFor: %v", err)
	}
	for _, parts := range [][]string{{"workspace", "inbox"}, {"workspace", "results"}, {"workspace", "requests"}, {"workspace", "quarantine"}} {
		fi, err := os.Stat(filepath.Join(append([]string{dir}, parts...)...))
		if err != nil || !fi.IsDir() {
			t.Fatalf("layout missing %v: %v", parts, err)
		}
	}
	// A non-directory component must fail closed.
	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "workspace"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := worldadapter.EnsureLayoutFor(cfg, badDir); err == nil {
		t.Fatal("EnsureLayout accepted a regular file as workspace dir")
	}
	// Unknown adapter names are not resolvable (config.Validate rejects them first).
	badCfg := config.Default()
	badCfg.WorldAdapter = "other"
	if a, err := worldadapter.ForConfig(badCfg, dir); err == nil || a != nil {
		t.Fatalf("unknown adapter ForConfig = %v, %v", a, err)
	}
	if dirs := worldadapter.ArtifactDirsFor(badCfg); dirs != nil {
		t.Fatalf("unknown adapter ArtifactDirsFor = %v", dirs)
	}
}

func TestAdapterValidateRequest(t *testing.T) {
	a := workspaceAdapter(t, workspaceCfg(), t.TempDir())
	fa, ok := a.(worldadapter.FileAdapter)
	if !ok {
		t.Fatalf("workspace adapter does not implement FileAdapter: %T", a)
	}
	if a.Name() != config.WorldAdapterWorkspace || fa.EffectType() != core.WorldEffectRequest ||
		!reflect.DeepEqual(fa.TargetDir(), []string{"workspace", "requests"}) || fa.ArtifactSuffix() != ".json" {
		t.Fatalf("adapter metadata mismatch: %s %s %v %s", a.Name(), fa.EffectType(), fa.TargetDir(), fa.ArtifactSuffix())
	}
	if !reflect.DeepEqual(a.StateDirs(), [][]string{{"workspace"}}) {
		t.Fatalf("workspace StateDirs = %v", a.StateDirs())
	}
	id := "e-0123456789abcdef"
	hash := strings.Repeat("a", 64)
	good := core.EffectRequested{ID: id, Type: core.WorldEffectRequest, KindName: "noticed", Delivery: core.DeliveryInlineTrusted, TaskHash: hash}
	if err := a.ValidateRequest(good); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	bad := []core.EffectRequested{
		{ID: id, Type: "write-journal", TaskHash: hash},
		{ID: id, Type: core.WorldEffectRequest, Delivery: core.DeliveryAsync, TaskHash: hash},
		{ID: id, Type: core.WorldEffectRequest, To: "peer-a", TaskHash: hash},
		{ID: "bad", Type: core.WorldEffectRequest, TaskHash: hash},
		{ID: id, Type: core.WorldEffectRequest, TaskHash: "short"},
	}
	for _, req := range bad {
		if err := a.ValidateRequest(req); err == nil {
			t.Fatalf("ValidateRequest accepted %+v", req)
		}
	}
}

func TestScannerTaskAndResultLifecycle(t *testing.T) {
	dir := t.TempDir()
	a := workspaceAdapter(t, workspaceCfg(), dir)
	inbox := filepath.Join(dir, "workspace", "inbox")
	results := filepath.Join(dir, "workspace", "results")

	// Non-protocol files are ignored (workers write *.tmp then rename).
	if err := os.WriteFile(filepath.Join(inbox, "task.json.tmp"), []byte("partial"), 0o644); err != nil {
		t.Fatal(err)
	}
	if evs := a.Sense(); len(evs) != 0 {
		t.Fatalf("temp file sensed: %+v", evs)
	}

	taskBytes := []byte(`{"schema":1,"id":"task-001","ref":"demo"}`)
	if err := os.WriteFile(filepath.Join(inbox, "task.json"), taskBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	evs := a.Sense()
	if len(evs) != 1 {
		t.Fatalf("task sense = %+v, want one Perceived", evs)
	}
	perc, ok := evs[0].(core.Perceived)
	if !ok {
		t.Fatalf("task event %T, want Perceived", evs[0])
	}
	wantHash := shaHex(taskBytes)
	if perc.Source != core.WorldSourceWorkspace || perc.Hash != wantHash || perc.Size != int64(len(taskBytes)) || !perc.IsNovel || perc.Preview != "" {
		t.Fatalf("task Perceived = %+v", perc)
	}
	if evs := a.Sense(); len(evs) != 0 {
		t.Fatalf("unchanged task re-sensed: %+v", evs)
	}

	id := "e-0123456789abcdef"
	resultBytes := []byte(`{"schema":1,"request_id":"` + id + `","task_hash":"` + wantHash + `","ok":true,"code":"done"}`)
	if err := os.WriteFile(filepath.Join(results, "result.json"), resultBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	evs = a.Sense()
	if len(evs) != 1 {
		t.Fatalf("result sense = %+v, want one WorldResult", evs)
	}
	res, ok := evs[0].(core.WorldResult)
	if !ok {
		t.Fatalf("result event %T, want WorldResult", evs[0])
	}
	if res != (core.WorldResult{RequestID: id, TaskHash: wantHash, OK: true, Code: "done"}) {
		t.Fatalf("WorldResult = %+v", res)
	}
	if evs := a.Sense(); len(evs) != 0 {
		t.Fatalf("unchanged result re-sensed: %+v", evs)
	}

	// A changed result file is re-sensed with the new content.
	resultBytes2 := []byte(`{"schema":1,"request_id":"` + id + `","task_hash":"` + wantHash + `","ok":false,"code":"busy"}`)
	if err := os.WriteFile(filepath.Join(results, "result.json"), resultBytes2, 0o644); err != nil {
		t.Fatal(err)
	}
	evs = a.Sense()
	if len(evs) != 1 {
		t.Fatalf("changed result sense = %+v, want one WorldResult", evs)
	}
	if res := evs[0].(core.WorldResult); res.OK || res.Code != "busy" {
		t.Fatalf("changed WorldResult = %+v", res)
	}

	// A new task with the same content (seen before) still yields a fresh
	// Perceived event; the reducer dedupes by hash. Content change yields a new hash.
	if err := os.WriteFile(filepath.Join(inbox, "task2.json"), []byte(`{"schema":1,"id":"task-002"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	evs = a.Sense()
	if len(evs) != 1 {
		t.Fatalf("second task sense = %+v, want one Perceived", evs)
	}
	if perc := evs[0].(core.Perceived); perc.Hash != shaHex([]byte(`{"schema":1,"id":"task-002"}`)) {
		t.Fatalf("second task hash = %s", perc.Hash)
	}
}

func TestScannerQuarantineMalformedAndOversize(t *testing.T) {
	dir := t.TempDir()
	a := workspaceAdapter(t, workspaceCfg(), dir)
	inbox := filepath.Join(dir, "workspace", "inbox")

	if err := os.WriteFile(filepath.Join(inbox, "bad.json"), []byte(`{not json`), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := a.Sense()
	if len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltCaps}) {
		t.Fatalf("malformed task sense = %+v, want HaltCaps", evs)
	}
	if _, err := os.Stat(filepath.Join(inbox, "bad.json")); !os.IsNotExist(err) {
		t.Fatalf("malformed task not moved out of inbox: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace", "quarantine", "bad.json")); err != nil {
		t.Fatalf("malformed task not quarantined: %v", err)
	}
	if evs := a.Sense(); len(evs) != 0 {
		t.Fatalf("quarantined malformed task re-sensed: %+v", evs)
	}

	// Unknown field is protocol-invalid and quarantined the same way.
	if err := os.WriteFile(filepath.Join(inbox, "extra.json"), []byte(`{"schema":1,"id":"ok","ref":"x","extra":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if evs := a.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltCaps}) {
		t.Fatalf("unknown-field task sense = %+v, want HaltCaps", evs)
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace", "quarantine", "extra.json")); err != nil {
		t.Fatalf("unknown-field task not quarantined: %v", err)
	}

	// Oversize task: quarantined without being read as a task.
	small := workspaceCfg()
	small.MaxBytesPerFile = 32
	dir2 := t.TempDir()
	a2 := workspaceAdapter(t, small, dir2)
	inbox2 := filepath.Join(dir2, "workspace", "inbox")
	big := []byte(`{"schema":1,"id":"task-with-a-very-long-id-beyond-32-bytes"}`)
	if err := os.WriteFile(filepath.Join(inbox2, "big.json"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	if evs := a2.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltCaps}) {
		t.Fatalf("oversize task sense = %+v, want HaltCaps", evs)
	}
	if _, err := os.Stat(filepath.Join(dir2, "workspace", "quarantine", "big.json")); err != nil {
		t.Fatalf("oversize task not quarantined: %v", err)
	}

	// Malformed result is treated the same (parse caps).
	if err := os.WriteFile(filepath.Join(dir, "workspace", "results", "bad.json"), []byte(`{"schema":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if evs := a.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltCaps}) {
		t.Fatalf("malformed result sense = %+v, want HaltCaps", evs)
	}
	if _, err := os.Stat(filepath.Join(dir, "workspace", "quarantine", "bad.json.1")); err != nil {
		// Quarantine name may collide with the earlier bad.json; any suffixed copy is fine.
		if _, err2 := os.Stat(filepath.Join(dir, "workspace", "quarantine", "bad.json")); err2 != nil {
			t.Fatalf("malformed result not quarantined: %v / %v", err, err2)
		}
	}
}

func TestScannerQuarantineNameCollisions(t *testing.T) {
	dir := t.TempDir()
	a := workspaceAdapter(t, workspaceCfg(), dir)
	qdir := filepath.Join(dir, "workspace", "quarantine")
	if err := os.WriteFile(filepath.Join(qdir, "bad.json"), []byte("existing"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "workspace", "inbox", "bad.json"), []byte(`{bad`), 0o644); err != nil {
		t.Fatal(err)
	}
	if evs := a.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltCaps}) {
		t.Fatalf("collision sense = %+v", evs)
	}
	old, err := os.ReadFile(filepath.Join(qdir, "bad.json"))
	if err != nil || string(old) != "existing" {
		t.Fatalf("existing quarantine file clobbered: %q %v", old, err)
	}
	if _, err := os.Stat(filepath.Join(qdir, "bad.json.1")); err != nil {
		t.Fatalf("colliding quarantine file not suffixed: %v", err)
	}
}

func TestScannerRejectsHardLinkAndSymlink(t *testing.T) {
	dir := t.TempDir()
	a := workspaceAdapter(t, workspaceCfg(), dir)
	inbox := filepath.Join(dir, "workspace", "inbox")
	content := []byte(`{"schema":1,"id":"task-001"}`)
	if err := os.WriteFile(filepath.Join(inbox, "task.json"), content, 0o644); err != nil {
		t.Fatal(err)
	}
	// Hard link: a plain regular file with a second name; refuse fail-closed.
	if err := os.Link(filepath.Join(inbox, "task.json"), filepath.Join(inbox, "linked.json")); err == nil {
		evs := a.Sense()
		if len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltPerceive}) {
			t.Fatalf("hard-linked task sense = %+v, want HaltPerceive", evs)
		}
	} else {
		t.Logf("hard links unsupported on this host: %v", err)
	}

	// Symlink to a file outside the inbox.
	dir2 := t.TempDir()
	a2 := workspaceAdapter(t, workspaceCfg(), dir2)
	inbox2 := filepath.Join(dir2, "workspace", "inbox")
	outside := filepath.Join(dir2, "outside.json")
	if err := os.WriteFile(outside, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(inbox2, "link.json")); err == nil {
		evs := a2.Sense()
		if len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltPerceive}) {
			t.Fatalf("symlinked task sense = %+v, want HaltPerceive", evs)
		}
	} else {
		t.Logf("symlinks unsupported on this host: %v", err)
	}
}

func TestScannerRejectsJunctionChannelRoot(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("junction test is windows-only")
	}
	dir := t.TempDir()
	a := workspaceAdapter(t, workspaceCfg(), dir)
	inbox := filepath.Join(dir, "workspace", "inbox")
	if err := os.Remove(inbox); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "task.json"), []byte(`{"schema":1,"id":"task-001"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", inbox, outside).CombinedOutput(); err != nil {
		t.Skipf("cannot create junction on this host: %v (%s)", err, out)
	}
	evs := a.Sense()
	if len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltPerceive}) {
		t.Fatalf("junctioned inbox sense = %+v, want HaltPerceive", evs)
	}
}

func TestScannerMissingChannelHalts(t *testing.T) {
	dir := t.TempDir()
	a := workspaceAdapter(t, workspaceCfg(), dir)
	if err := os.Remove(filepath.Join(dir, "workspace", "results")); err != nil {
		t.Fatal(err)
	}
	if evs := a.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltPerceive}) {
		t.Fatalf("missing results sense = %+v, want HaltPerceive", evs)
	}
	missing := t.TempDir()
	a2 := workspaceAdapter(t, workspaceCfg(), missing)
	if err := os.RemoveAll(filepath.Join(missing, "workspace")); err != nil {
		t.Fatal(err)
	}
	if evs := a2.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltPerceive}) {
		t.Fatalf("missing workspace sense = %+v, want HaltPerceive", evs)
	}
	emptyDir := t.TempDir()
	a3, err := worldadapter.ForConfig(workspaceCfg(), emptyDir)
	if err != nil {
		t.Fatal(err)
	}
	if evs := a3.Sense(); len(evs) != 1 || evs[0] != (core.Halted{Reason: core.HaltPerceive}) {
		t.Fatalf("missing layout sense = %+v, want HaltPerceive", evs)
	}
}

func TestScannerRotationCoversAllFiles(t *testing.T) {
	cfg := workspaceCfg()
	cfg.FilesPerScan = 1
	dir := t.TempDir()
	a := workspaceAdapter(t, cfg, dir)
	inbox := filepath.Join(dir, "workspace", "inbox")
	tasks := [][]byte{
		[]byte(`{"schema":1,"id":"task-a"}`),
		[]byte(`{"schema":1,"id":"task-b"}`),
	}
	for i, name := range []string{"a.json", "b.json"} {
		if err := os.WriteFile(filepath.Join(inbox, name), tasks[i], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		for _, ev := range a.Sense() {
			if p, ok := ev.(core.Perceived); ok {
				seen[p.Hash] = true
			}
		}
	}
	for _, b := range tasks {
		if !seen[shaHex(b)] {
			t.Fatalf("rotation starved task %s; seen=%v", b, seen)
		}
	}
}

func TestScannerTempFilesDoNotStarveCandidates(t *testing.T) {
	cfg := workspaceCfg()
	cfg.FilesPerScan = 1
	dir := t.TempDir()
	a := workspaceAdapter(t, cfg, dir)
	inbox := filepath.Join(dir, "workspace", "inbox")
	for i := 0; i < 250; i++ {
		name := fmt.Sprintf("tmp-%03d.json.tmp", i)
		if err := os.WriteFile(filepath.Join(inbox, name), []byte("partial"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	task := []byte(`{"schema":1,"id":"real-task"}`)
	if err := os.WriteFile(filepath.Join(inbox, "a.json"), task, 0o644); err != nil {
		t.Fatal(err)
	}
	evs := a.Sense()
	if len(evs) != 1 {
		t.Fatalf("Sense with 250 temp files = %+v, want one Perceived task", evs)
	}
	if perc, ok := evs[0].(core.Perceived); !ok || perc.Hash != shaHex(task) {
		t.Fatalf("event = %+v, want task Perceived", evs[0])
	}
}

func TestScannerCursorStableWhenProcessedFileVanishes(t *testing.T) {
	cfg := workspaceCfg()
	cfg.FilesPerScan = 1
	dir := t.TempDir()
	a := workspaceAdapter(t, cfg, dir)
	inbox := filepath.Join(dir, "workspace", "inbox")
	if err := os.WriteFile(filepath.Join(inbox, "m.json"), []byte(`{"schema":1,"id":"m"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "z.json"), []byte(`{"schema":1,"id":"z"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := a.Sense()
	if len(evs) != 1 {
		t.Fatalf("first scan = %+v, want one task", evs)
	}
	if p, ok := evs[0].(core.Perceived); !ok || p.Hash != shaHex([]byte(`{"schema":1,"id":"m"}`)) {
		t.Fatalf("first scan event = %+v, want m", evs[0])
	}
	// The last-processed file is gone and a new earlier-sorting file appears:
	// rotation must restart from the first candidate (a.json), not from a stale
	// positional index that would skip a.json and reprocess z.json.
	if err := os.Remove(filepath.Join(inbox, "m.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "a.json"), []byte(`{"schema":1,"id":"a"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	evs = a.Sense()
	if len(evs) != 1 {
		t.Fatalf("second scan = %+v, want one task", evs)
	}
	if p, ok := evs[0].(core.Perceived); !ok || p.Hash != shaHex([]byte(`{"schema":1,"id":"a"}`)) {
		t.Fatalf("second scan event = %+v, want a (cursor restarted from first candidate)", evs[0])
	}
	// Wrap-around reaches the remaining task next.
	evs = a.Sense()
	if len(evs) != 1 {
		t.Fatalf("third scan = %+v, want one task", evs)
	}
	if p, ok := evs[0].(core.Perceived); !ok || p.Hash != shaHex([]byte(`{"schema":1,"id":"z"}`)) {
		t.Fatalf("third scan event = %+v, want z", evs[0])
	}
}
