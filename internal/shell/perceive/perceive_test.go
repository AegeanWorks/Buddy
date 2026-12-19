package perceive_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/perceive"
)

func world(t *testing.T) string {
	t.Helper()
	w := t.TempDir()
	if err := os.MkdirAll(filepath.Join(w, "inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestSenseReadDirErrorFailsClosed(t *testing.T) {
	w := world(t)
	p := perceive.New(w, config.Default()) // resolves the inbox root at construction
	inbox := filepath.Join(w, "inbox")
	if err := os.RemoveAll(inbox); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inbox, []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("expected one HaltPerceive, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltPerceive {
		t.Fatalf("expected Halted{HaltPerceive}, got %+v", evs[0])
	}
}

func TestSenseRegularFile(t *testing.T) {
	w := world(t)
	if err := os.WriteFile(filepath.Join(w, "inbox", "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, config.Default())
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("expected 1 perceived, got %d", len(evs))
	}
	if _, ok := evs[0].(core.Perceived); !ok {
		t.Fatalf("expected Perceived, got %T", evs[0])
	}
}

func TestSenseDeduplicates(t *testing.T) {
	w := world(t)
	os.WriteFile(filepath.Join(w, "inbox", "a.txt"), []byte("hi"), 0o644)
	p := perceive.New(w, config.Default())
	if n := len(p.Sense()); n != 1 {
		t.Fatalf("first sense: %d", n)
	}
	if n := len(p.Sense()); n != 0 {
		t.Fatalf("second sense should dedupe, got %d", n)
	}
}

func TestSenseRefusesOversize(t *testing.T) {
	w := world(t)
	cfg := config.Default()
	cfg.MaxBytesPerFile = 4
	if err := os.WriteFile(filepath.Join(w, "inbox", "big.txt"), []byte("way too long"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, cfg)
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("oversize file should emit a caps halt, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltCaps {
		t.Fatalf("expected Halted{HaltCaps}, got %+v", evs[0])
	}
	if _, err := os.Stat(filepath.Join(w, "quarantine", "big.txt")); err != nil {
		t.Fatalf("oversize file should be quarantined: %v", err)
	}
	if _, err := os.Stat(filepath.Join(w, "inbox", "big.txt")); !os.IsNotExist(err) {
		t.Fatalf("oversize file should be moved out of inbox, err=%v", err)
	}
	// Re-scanning after quarantine emits nothing (the file is gone from inbox).
	if n := len(p.Sense()); n != 0 {
		t.Fatalf("rescan after quarantine should emit nothing, got %d", n)
	}
	// A second oversize file with the same name collides and gets a numeric suffix.
	if err := os.WriteFile(filepath.Join(w, "inbox", "big.txt"), []byte("way too long 2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if evs := p.Sense(); len(evs) != 1 {
		t.Fatalf("second oversize file should emit caps halt, got %v", evs)
	}
	if _, err := os.Stat(filepath.Join(w, "quarantine", "big.txt.1")); err != nil {
		t.Fatalf("colliding quarantine name should get a numeric suffix: %v", err)
	}
}

func TestSenseRefusesSymlink(t *testing.T) {
	w := world(t)
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(w, "inbox", "link.txt")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("symlink not permitted on this platform:", err)
	}
	p := perceive.New(w, config.Default())
	if n := len(p.Sense()); n != 0 {
		t.Fatalf("symlink must be refused, got %d", n)
	}
}

// The per-scan cap must bound the number of entries EXAMINED, so a huge inbox
// cannot make a tick unbounded. 5 files with cap 2 -> at most 2 perceived.
func TestSenseCapsExaminedEntries(t *testing.T) {
	w := world(t)
	for i := 0; i < 5; i++ {
		name := filepath.Join(w, "inbox", string(rune('a'+i))+".txt")
		if err := os.WriteFile(name, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.FilesPerScan = 2
	p := perceive.New(w, cfg)
	total := 0
	// Fair rotation: every scan examines at most 2 entries, and successive scans
	// eventually perceive files past the first lexical batch (no starvation).
	for scan := 0; scan < 3; scan++ {
		evs := p.Sense()
		if len(evs) > 2 {
			t.Fatalf("scan %d: FilesPerScan=2 must bound examined entries; got %d events", scan, len(evs))
		}
		total += len(evs)
	}
	if total != 5 {
		t.Fatalf("expected all 5 files perceived across rotated scans, got %d", total)
	}
	// After a full rotation with no changes, stat-first emits nothing.
	for scan := 0; scan < 4; scan++ {
		if n := len(p.Sense()); n != 0 {
			t.Fatalf("scan %d: unchanged inbox should emit nothing, got %d", scan, n)
		}
	}
}

// Changed content under the same name is re-emitted (new hash).
func TestSenseReemitsChangedContent(t *testing.T) {
	w := world(t)
	path := filepath.Join(w, "inbox", "a.txt")
	if err := os.WriteFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, config.Default())
	first := p.Sense()
	if len(first) != 1 {
		t.Fatalf("expected 1 event, got %d", len(first))
	}
	// change content and bump mtime
	if err := os.WriteFile(path, []byte("two -- different"), 0o644); err != nil {
		t.Fatal(err)
	}
	second := p.Sense()
	if len(second) != 1 {
		t.Fatalf("changed content should re-emit, got %d", len(second))
	}
	h1 := first[0].(core.Perceived).Hash
	h2 := second[0].(core.Perceived).Hash
	if h1 == h2 {
		t.Fatalf("hash did not change after content change")
	}
}

func TestSenseRedactionFlagsSecretsAndStripsControlChars(t *testing.T) {
	w := world(t)
	content := "hello \x01 world\npassword=supersecretvalue\na@b.com\n" // aikit:allow-secret -- fake fixture to exercise redaction classification, not a credential
	if err := os.WriteFile(filepath.Join(w, "inbox", "s.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, config.Default())
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("expected 1 event, got %d", len(evs))
	}
	ev := evs[0].(core.Perceived)
	if ev.Classification != "sensitive_unclassified" {
		t.Fatalf("expected sensitive classification, got %q", ev.Classification)
	}
	if strings.ContainsRune(ev.Preview, '\x01') {
		t.Fatalf("preview still contains control char: %q", ev.Preview)
	}
	// Preview is memory-only: the logged JSON must not contain the raw secret.
	_, payload, err := core.Encode(ev)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "supersecretvalue") {
		t.Fatalf("raw preview leaked into logged payload: %s", payload)
	}
	if !strings.Contains(string(payload), "sensitive_unclassified") {
		t.Fatalf("classification missing from logged payload: %s", payload)
	}
}

// Unicode C1 controls and format/bidi controls must be stripped from the
// in-memory preview while printable non-ASCII text is preserved.
func TestSensePreviewStripsUnicodeControls(t *testing.T) {
	w := world(t)
	content := "ok café\u009b\u202e\u202d\u0085 end"
	if err := os.WriteFile(filepath.Join(w, "inbox", "uni.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := perceive.New(w, config.Default()).Sense()[0].(core.Perceived)
	for _, bad := range []rune{0x9b, 0x202e, 0x202d, 0x85} {
		if strings.ContainsRune(ev.Preview, bad) {
			t.Fatalf("preview kept control U+%04X: %q", bad, ev.Preview)
		}
	}
	if !strings.Contains(ev.Preview, "ok café") || !strings.Contains(ev.Preview, "end") {
		t.Fatalf("preview lost printable text: %q", ev.Preview)
	}
}

func TestSensePreviewCapped(t *testing.T) {
	w := world(t)
	cfg := config.Default()
	cfg.MaxLineLen = 8
	if err := os.WriteFile(filepath.Join(w, "inbox", "a.txt"), []byte("abcdefghijklmnop"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, cfg)
	ev := p.Sense()[0].(core.Perceived)
	if len(ev.Preview) != 8 {
		t.Fatalf("preview should be capped at 8 bytes, got %q", ev.Preview)
	}
}

func TestSensePlainContentStillLoggedWithoutPreview(t *testing.T) {
	w := world(t)
	if err := os.WriteFile(filepath.Join(w, "inbox", "plain.txt"), []byte("just a plain note"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := perceive.New(w, config.Default())
	ev := p.Sense()[0].(core.Perceived)
	if ev.Classification != "" {
		t.Fatalf("plain content must not be flagged, got %q", ev.Classification)
	}
	_, payload, _ := core.Encode(ev)
	if strings.Contains(string(payload), "just a plain note") {
		t.Fatalf("preview leaked into log payload: %s", payload)
	}
}

// A hard link in the inbox is a regular file pointing at content outside the
// world; perceive must refuse it (link count > 1).
func TestSenseRefusesHardLink(t *testing.T) {
	w := world(t)
	outside := filepath.Join(filepath.Dir(w), "secret.txt")
	if err := os.WriteFile(outside, []byte("outside secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(w, "inbox", "hard.txt")); err != nil {
		t.Skip("hard links not permitted on this platform:", err)
	}
	p := perceive.New(w, config.Default())
	if evs := p.Sense(); len(evs) != 0 {
		t.Fatalf("hard-linked inbox file must be refused, got %d events", len(evs))
	}
}

// A capped inbox must still reap deleted entries and must not re-emit surviving
// unexamined files as novel after rotation.
func TestSenseCappedReapsDeletedWithoutReemittingSurvivors(t *testing.T) {
	w := world(t)
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		if err := os.WriteFile(filepath.Join(w, "inbox", n+".txt"), []byte(n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.FilesPerScan = 2
	p := perceive.New(w, cfg)
	emitted := 0
	for i := 0; i < 3; i++ {
		emitted += len(p.Sense())
	}
	if emitted != 5 {
		t.Fatalf("expected 5 initial perceptions, got %d", emitted)
	}
	if err := os.Remove(filepath.Join(w, "inbox", "c.txt")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		if evs := p.Sense(); len(evs) != 0 {
			t.Fatalf("surviving files must not be re-emitted, got %d", len(evs))
		}
	}
	// Recreate the deleted name: it must be perceived as novel again (state reaped).
	if err := os.WriteFile(filepath.Join(w, "inbox", "c.txt"), []byte("c"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := 0
	for i := 0; i < 3; i++ {
		got += len(p.Sense())
	}
	if got != 1 {
		t.Fatalf("recreated file should be perceived exactly once, got %d", got)
	}
}

// Secret beyond the preview cap still classifies the file, while the preview
// stays capped and omits the secret.
func TestSenseSecretBeyondPreviewCapClassified(t *testing.T) {
	w := world(t)
	cfg := config.Default()
	cfg.MaxLineLen = 16
	content := strings.Repeat("a", 100) + " password=supersecretvalue"
	if err := os.WriteFile(filepath.Join(w, "inbox", "late.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := perceive.New(w, cfg).Sense()[0].(core.Perceived)
	if ev.Classification != "sensitive_unclassified" {
		t.Fatalf("secret beyond preview cap not classified: %q", ev.Classification)
	}
	if len(ev.Preview) > 16 || strings.Contains(ev.Preview, "supersecret") {
		t.Fatalf("preview leaked/capped wrong: %q", ev.Preview)
	}
}

// FilesPerScan bounds ENTRIES (directories included): with cap=1 and a dir
// sorting before a file, the dir consumes the scan and the file is perceived on
// the next rotated scan instead of the same tick.
func TestSenseCapCountsDirectoryEntries(t *testing.T) {
	w := world(t)
	if err := os.Mkdir(filepath.Join(w, "inbox", "a_dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w, "inbox", "b.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.FilesPerScan = 1
	p := perceive.New(w, cfg)
	first := len(p.Sense())
	second := len(p.Sense())
	if first != 0 || second != 1 {
		t.Fatalf("expected dir to consume first capped scan (0 then 1), got %d then %d", first, second)
	}
}

// A secret split across the 32 KiB read-chunk boundary must still be classified:
// the scan carries a tail overlap across chunks.
func TestSenseSecretAcrossChunkBoundary(t *testing.T) {
	w := world(t)
	prefix := strings.Repeat("x", 32*1024-4)        // AKIA starts 4 bytes before the boundary
	content := prefix + "AKIA" + "ABCDEFGHIJKLMNOP" // fake AWS-shaped fixture split so the scanner does not flag it
	if err := os.WriteFile(filepath.Join(w, "inbox", "boundary.txt"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := perceive.New(w, config.Default()).Sense()[0].(core.Perceived)
	if ev.Classification != "sensitive_unclassified" {
		t.Fatalf("boundary-spanning secret not classified: %q", ev.Classification)
	}
}

func TestSenseLongSecretAcrossChunkBoundary(t *testing.T) {
	w := world(t)
	token := "eyJ" + strings.Repeat("a", 1000) + "." + strings.Repeat("b", 30) + "." + strings.Repeat("c", 30)
	prefix := strings.Repeat("x", 32*1024-500)
	if err := os.WriteFile(filepath.Join(w, "inbox", "long-boundary.txt"), []byte(prefix+token), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := perceive.New(w, config.Default()).Sense()[0].(core.Perceived)
	if ev.Classification != "sensitive_unclassified" {
		t.Fatalf("long boundary-spanning secret not classified: %q", ev.Classification)
	}
}

func TestSenseRootSwapAfterStartFailsClosed(t *testing.T) {
	w := world(t)
	p := perceive.New(w, config.Default())
	inbox := filepath.Join(w, "inbox")
	outside := t.TempDir()
	if err := os.RemoveAll(inbox); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, inbox); err != nil {
		if mk := exec.Command("cmd", "/c", "mklink", "/J", inbox, outside); mk.Run() != nil {
			t.Skip("symlinks/junctions not permitted on this platform:", err)
		}
	}
	evs := p.Sense()
	if len(evs) != 1 {
		t.Fatalf("swapped inbox root must emit one halt, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltPerceive {
		t.Fatalf("expected Halted{HaltPerceive}, got %+v", evs[0])
	}
}

// Quarantine must not move a file through a symlinked quarantine root: the caps
// halt is still emitted (fail closed) and the file stays in the inbox.
func TestSenseOversizeQuarantineRefusesLinkedRoot(t *testing.T) {
	w := world(t)
	outside := filepath.Join(t.TempDir(), "outside-q")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	qlink := filepath.Join(w, "quarantine")
	if err := os.Symlink(outside, qlink); err != nil {
		// Windows without symlink privilege: a directory junction needs none.
		if mk := exec.Command("cmd", "/c", "mklink", "/J", qlink, outside); mk.Run() != nil {
			t.Skip("symlinks/junctions not permitted on this platform:", err)
		}
	}
	cfg := config.Default()
	cfg.MaxBytesPerFile = 4
	if err := os.WriteFile(filepath.Join(w, "inbox", "big.txt"), []byte("way too long"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := perceive.New(w, cfg).Sense()
	if len(evs) != 1 {
		t.Fatalf("caps halt must still be emitted, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltCaps {
		t.Fatalf("expected Halted{HaltCaps}, got %+v", evs[0])
	}
	if _, err := os.Stat(filepath.Join(w, "inbox", "big.txt")); err != nil {
		t.Fatalf("file must not be moved through linked quarantine root: %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("outside quarantine dir received entries: %v", entries)
	}
}

// A quarantine path that exists as a regular file refuses the move (fail closed):
// HaltCaps is still emitted and the inbox file stays put.
func TestSenseOversizeQuarantineRootIsFile(t *testing.T) {
	w := world(t)
	if err := os.WriteFile(filepath.Join(w, "quarantine"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.MaxBytesPerFile = 4
	if err := os.WriteFile(filepath.Join(w, "inbox", "big.txt"), []byte("way too long"), 0o644); err != nil {
		t.Fatal(err)
	}
	evs := perceive.New(w, cfg).Sense()
	if len(evs) != 1 {
		t.Fatalf("expected caps halt, got %v", evs)
	}
	if _, err := os.Stat(filepath.Join(w, "inbox", "big.txt")); err != nil {
		t.Fatalf("file must stay in inbox when quarantine root is not a directory: %v", err)
	}
}

// The quarantine collision loop picks the first free suffix (name.2 when name and
// name.1 already exist).
func TestSenseQuarantineSecondCollision(t *testing.T) {
	w := world(t)
	if err := os.MkdirAll(filepath.Join(w, "quarantine"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"big.txt", "big.txt.1"} {
		if err := os.WriteFile(filepath.Join(w, "quarantine", n), []byte("existing"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := config.Default()
	cfg.MaxBytesPerFile = 4
	if err := os.WriteFile(filepath.Join(w, "inbox", "big.txt"), []byte("way too long"), 0o644); err != nil {
		t.Fatal(err)
	}
	perceive.New(w, cfg).Sense()
	if _, err := os.Stat(filepath.Join(w, "quarantine", "big.txt.2")); err != nil {
		t.Fatalf("expected quarantine to land on big.txt.2: %v", err)
	}
}

// An ingest exceeding ParseMs is treated like any other caps breach: confined,
// quarantined, and halted with HaltCaps (never silently retried forever).
func TestSenseParseBudgetQuarantines(t *testing.T) {
	w := world(t)
	cfg := config.Default()
	cfg.ParseMs = 1 // 1 ms parse budget; a 1 MiB hashed/scanned file exceeds it
	payload := []byte(strings.Repeat("ab", (1<<20)/2))
	if err := os.WriteFile(filepath.Join(w, "inbox", "heavy.txt"), payload, 0o644); err != nil {
		t.Fatal(err)
	}
	evs := perceive.New(w, cfg).Sense()
	if len(evs) != 1 {
		t.Fatalf("expected a single caps halt, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltCaps {
		t.Fatalf("expected Halted{HaltCaps}, got %+v", evs[0])
	}
	if _, err := os.Stat(filepath.Join(w, "inbox", "heavy.txt")); !os.IsNotExist(err) {
		t.Fatalf("over-budget file should leave the inbox: err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(w, "quarantine", "heavy.txt")); err != nil {
		t.Fatalf("over-budget file should be quarantined: %v", err)
	}
}

// Cold-ingest budget gate (plan §3B ledger: cold scan p99 <= 300 ms): changing
// a batch of 64 KiB files forces the hash/preview/redaction path and must stay
// well inside the cold budget.
func TestSenseColdIngestBudgetGate(t *testing.T) {
	if testing.Short() {
		t.Skip("perf gate skipped under -short")
	}
	w := world(t)
	cfg := config.Default()
	cfg.FilesPerScan = 100
	cfg.ParseMs = 0                                       // isolate cold-ingest timing from parse-quarantine (tested separately)
	payload := []byte(strings.Repeat("abcdefgh", 8*1024)) // 64 KiB
	names := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		name := filepath.Join(w, "inbox", fmt.Sprintf("cold-%02d.txt", i))
		if err := os.WriteFile(name, payload, 0o644); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	p := perceive.New(w, cfg)
	_ = p.Sense() // warm all entries
	durs := make([]time.Duration, 0, 10)
	for round := 0; round < 10; round++ {
		for i, name := range names {
			stamp := time.Now().Add(time.Duration(round*100+i+1) * time.Second)
			if err := os.Chtimes(name, stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
		start := time.Now()
		_ = p.Sense()
		durs = append(durs, time.Since(start))
	}
	sort.Slice(durs, func(i, j int) bool { return durs[i] < durs[j] })
	p50 := durs[len(durs)/2]
	worst := durs[len(durs)-1]
	if p50 > 100*time.Millisecond {
		t.Fatalf("cold ingest p50 %s exceeds 100 ms budget (worst %s)", p50, worst)
	}
	if worst > 300*time.Millisecond {
		t.Fatalf("cold ingest worst %s exceeds 300 ms budget (p50 %s)", worst, p50)
	}
	t.Logf("cold ingest (10 x 64 KiB changed): p50 %s worst %s", p50, worst)
}

// An inbox root that is a link (or disappeared) must fail closed: Sense emits
// Halted{HaltPerceive} instead of silently ticking blind.
func TestSenseInvalidInboxRootHalts(t *testing.T) {
	w := world(t)
	if err := os.RemoveAll(filepath.Join(w, "inbox")); err != nil {
		t.Fatal(err)
	}
	evs := perceive.New(w, config.Default()).Sense()
	if len(evs) != 1 {
		t.Fatalf("missing inbox must emit one halt, got %v", evs)
	}
	if h, ok := evs[0].(core.Halted); !ok || h.Reason != core.HaltPerceive {
		t.Fatalf("expected Halted{HaltPerceive}, got %+v", evs[0])
	}
	// Linked inbox root is refused by New and also halts.
	w2 := world(t)
	outside := t.TempDir()
	if err := os.RemoveAll(filepath.Join(w2, "inbox")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(w2, "inbox")); err != nil {
		if mk := exec.Command("cmd", "/c", "mklink", "/J", filepath.Join(w2, "inbox"), outside); mk.Run() != nil {
			t.Skip("symlinks/junctions not permitted on this platform:", err)
		}
	}
	evs2 := perceive.New(w2, config.Default()).Sense()
	if len(evs2) != 1 {
		t.Fatalf("linked inbox must emit one halt, got %v", evs2)
	}
	if h, ok := evs2[0].(core.Halted); !ok || h.Reason != core.HaltPerceive {
		t.Fatalf("expected Halted{HaltPerceive}, got %+v", evs2[0])
	}
}
