package main

import (
	"os"
	"path/filepath"
	"testing"

	"buddy/internal/core"
	"buddy/internal/shell/store"
)

// state/kill triggers the same graceful sealed shutdown as a signal: ResumeNote
// + Dead(HaltKillSwitch) are appended, the state lock is released, and a later
// run sees a sealed organism.
func TestKillFileSealsRun(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "kill"), []byte("stop"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doRun([]string{"-dir", stateDir, "-world", world, "-ticks", "50", "-interval", "10ms"}); err != nil {
		t.Fatalf("doRun kill-file shutdown: %v", err)
	}
	recs, err := store.ReadSequenced(eventsPath(stateDir))
	if err != nil {
		t.Fatal(err)
	}
	sawDead := false
	for _, r := range recs {
		if d, ok := r.Event.(core.Dead); ok {
			sawDead = true
			if d.Reason != core.HaltKillSwitch {
				t.Fatalf("Dead reason = %v, want HaltKillSwitch", d.Reason)
			}
		}
	}
	if !sawDead {
		t.Fatal("kill-file shutdown must append Dead")
	}
	if !foldLog(t, stateDir).Dead {
		t.Fatal("kill-file shutdown must seal the organism")
	}
	// The lock must have been released (the watcher was cancelled+waited before
	// unlock).
	lock, err := store.AcquireLock(filepath.Join(stateDir, "lock"))
	if err != nil {
		t.Fatalf("state lock leaked after kill-file shutdown: %v", err)
	}
	lock.Release()
	if err := doRun([]string{"-dir", stateDir, "-world", world, "-ticks", "1"}); err == nil {
		t.Fatal("sealed organism must refuse to run after kill-file shutdown")
	}
}
