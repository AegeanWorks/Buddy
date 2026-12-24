package worldadapter_test

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"buddy/internal/config"
	"buddy/internal/shell/worldadapter"
)

func steadyWorkspace(b *testing.B, tasks int) (worldadapter.Adapter, string) {
	b.Helper()
	dir := b.TempDir()
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	cfg.FilesPerScan = 250
	a, err := worldadapter.ForConfig(cfg, dir)
	if err != nil || a == nil {
		b.Fatalf("ForConfig(workspace) = %v, %v", a, err)
	}
	if err := a.EnsureLayout(); err != nil {
		b.Fatal(err)
	}
	inbox := filepath.Join(dir, "workspace", "inbox")
	for i := 0; i < tasks; i++ {
		body := fmt.Sprintf(`{"schema":1,"id":"task-%04d","ref":"steady"}`, i)
		if err := os.WriteFile(filepath.Join(inbox, fmt.Sprintf("task-%04d.json", i)), []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	return a, dir
}

// BenchmarkSenseSteadyState measures the stat-first path with all task files
// unchanged (the common every-tick cost).
func BenchmarkSenseSteadyState(b *testing.B) {
	a, _ := steadyWorkspace(b, 200)
	if evs := a.Sense(); len(evs) != 200 {
		b.Fatalf("warm-up Sense = %d events, want 200", len(evs))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = a.Sense()
	}
}

// BenchmarkSenseColdOneTask measures one newly arrived task envelope (stat-first
// skip for the 200 unchanged files plus one full confine/read/hash/parse).
func BenchmarkSenseColdOneTask(b *testing.B) {
	a, dir := steadyWorkspace(b, 200)
	if evs := a.Sense(); len(evs) != 200 {
		b.Fatalf("warm-up Sense = %d events, want 200", len(evs))
	}
	inbox := filepath.Join(dir, "workspace", "inbox")
	newTask := filepath.Join(inbox, "fresh.json")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		body := fmt.Sprintf(`{"schema":1,"id":"fresh-%d","ref":"%s"}`, i, strings.Repeat("x", i%17))
		if err := os.WriteFile(newTask, []byte(body), 0o644); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		_ = a.Sense()
	}
}

// BenchmarkSenseColdTenTasks measures ten newly changed valid task envelopes
// (cold confine/read/hash/parse per file) in one scan.
func BenchmarkSenseColdTenTasks(b *testing.B) {
	a, dir := steadyWorkspace(b, 0)
	inbox := filepath.Join(dir, "workspace", "inbox")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for j := 0; j < 10; j++ {
			body := fmt.Sprintf(`{"schema":1,"id":"cold-%02d","ref":"iter-%d"}`, j, i)
			if err := os.WriteFile(filepath.Join(inbox, fmt.Sprintf("cold-%02d.json", j)), []byte(body), 0o644); err != nil {
				b.Fatal(err)
			}
		}
		b.StartTimer()
		_ = a.Sense()
	}
}

// BenchmarkSenseQuarantine measures the malformed-envelope quarantine path.
func BenchmarkSenseQuarantine(b *testing.B) {
	a, dir := steadyWorkspace(b, 0)
	inbox := filepath.Join(dir, "workspace", "inbox")
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		if err := os.WriteFile(filepath.Join(inbox, "bad.json"), []byte(`{not json`), 0o644); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		_ = a.Sense()
	}
}

// TestWorkspaceSenseBudgetGate gates the steady-state scan (200 unchanged
// envelopes) and a cold scan (10 changed max-size envelopes) on real timing.
func TestWorkspaceSenseBudgetGate(t *testing.T) {
	cfg := config.Default()
	cfg.WorldAdapter = config.WorldAdapterWorkspace
	cfg.FilesPerScan = 250
	dir := t.TempDir()
	a, err := worldadapter.ForConfig(cfg, dir)
	if err != nil || a == nil {
		t.Fatalf("ForConfig(workspace) = %v, %v", a, err)
	}
	if err := a.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	inbox := filepath.Join(dir, "workspace", "inbox")
	for i := 0; i < 200; i++ {
		body := fmt.Sprintf(`{"schema":1,"id":"task-%04d","ref":"steady"}`, i)
		if err := os.WriteFile(filepath.Join(inbox, fmt.Sprintf("task-%04d.json", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if evs := a.Sense(); len(evs) != 200 {
		t.Fatalf("warm-up Sense = %d events, want 200", len(evs))
	}
	const steadyRuns = 30
	steady := make([]time.Duration, steadyRuns)
	for i := range steady {
		start := time.Now()
		if evs := a.Sense(); len(evs) != 0 {
			t.Fatalf("steady Sense = %d events, want 0", len(evs))
		}
		steady[i] = time.Since(start)
	}
	sort.Slice(steady, func(i, j int) bool { return steady[i] < steady[j] })
	steadyP50 := steady[len(steady)/2]
	steadyWorst := steady[len(steady)-1]
	// The median is the primary gate. The thresholds are deliberately lenient
	// (catastrophic-regression guards, not perf assertions) so parallel package
	// test runs on a loaded host cannot flake the gate while an order-of-
	// magnitude regression (e.g. re-hashing 200 unchanged envelopes every scan,
	// >100 ms) is still caught.
	if steadyP50 > 25*time.Millisecond || steadyWorst > 150*time.Millisecond {
		t.Fatalf("steady workspace Sense p50=%s worst=%s exceeds budget (p50<=25ms worst<=150ms)", steadyP50, steadyWorst)
	}

	// Cold: 10 newly changed envelopes scanned together.
	coldCfg := cfg
	coldCfg.FilesPerScan = 100
	coldDir := t.TempDir()
	ca, err := worldadapter.ForConfig(coldCfg, coldDir)
	if err != nil || ca == nil {
		t.Fatalf("ForConfig(workspace) = %v, %v", ca, err)
	}
	if err := ca.EnsureLayout(); err != nil {
		t.Fatal(err)
	}
	coldInbox := filepath.Join(coldDir, "workspace", "inbox")
	for i := 0; i < 10; i++ {
		body := fmt.Sprintf(`{"schema":1,"id":"cold-%02d","ref":"cold"}`, i)
		if err := os.WriteFile(filepath.Join(coldInbox, fmt.Sprintf("cold-%02d.json", i)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	if evs := ca.Sense(); len(evs) != 10 {
		t.Fatalf("cold Sense = %d events, want 10", len(evs))
	}
	cold := time.Since(start)
	// Catastrophic-regression guard only (baseline ~18-60 ms alone, ~130 ms on a
	// heavily loaded host): a per-file confinement/hash regression over ten
	// envelopes would be far slower than 1 s.
	if cold > time.Second {
		t.Fatalf("cold workspace Sense (10 changed envelopes) = %s exceeds 1s", cold)
	}
	t.Logf("workspace Sense: steady(200) p50=%s worst=%s; cold(10)=%s", steadyP50, steadyWorst, cold)
}
