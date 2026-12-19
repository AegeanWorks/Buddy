package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/session"
)

func TestInitForceClearsStaleKillFile(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "kill"), []byte("stop"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doInit([]string{"-dir", stateDir, "-world", world, "-force"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "kill")); !os.IsNotExist(err) {
		t.Fatalf("init --force must clear stale kill file, err=%v", err)
	}
}

func TestRecallConfinesWorldDocsAndSkipsLinks(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	secret := "OUTSIDE SECRET TOKEN"
	if err := os.WriteFile(outside, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(world, "notes")
	if err := os.WriteFile(filepath.Join(notes, "real.md"), []byte("real note"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(notes, "link.md")
	if err := os.Symlink(outside, link); err == nil {
		docs, err := readWorldDocs(world, "notes", "notes")
		if err != nil {
			t.Fatalf("readWorldDocs with skipped symlink: %v", err)
		}
		for _, d := range docs {
			if strings.Contains(d.Text, secret) {
				t.Fatal("recall escaped world through a symlink")
			}
		}
	}
	// A linked directory root must fail closed rather than read outside.
	if err := os.RemoveAll(notes); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), notes); err == nil {
		if _, err := readWorldDocs(world, "notes", "notes"); err == nil {
			t.Fatal("linked world/notes dir must be refused")
		}
	}
}

func TestConfinementRefusesLinksToReservedSiblingPaths(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	gitDir := filepath.Join(root, ".git")
	world := filepath.Join(root, "world")
	notes := filepath.Join(world, "notes")
	for _, d := range []string{state, gitDir, notes} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	targets := map[string]string{
		"events.log": filepath.Join(state, "events.log"),
		"config":     filepath.Join(gitDir, "config"),
		"secrets":    filepath.Join(root, "secrets.txt"),
	}
	for _, p := range targets {
		if err := os.WriteFile(p, []byte("RESERVED-OUTSIDE-SECRET"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Traversal/name shape checks hold even when link creation is unavailable.
	if _, _, err := confinedFile(notes, "../state/events.log"); err == nil {
		t.Fatal("confinedFile accepted traversal into sibling state dir")
	}
	if _, err := confinedDir(world, ".."); err == nil {
		t.Fatal("confinedDir accepted parent traversal")
	}
	if underRoot(world, filepath.Join(root, "state", "events.log")) {
		t.Fatal("sibling state events.log must be outside world root")
	}
	created := 0
	for name, target := range targets {
		link := filepath.Join(notes, "link-"+name)
		if err := os.Symlink(target, link); err == nil {
			created++
		} else if err := os.Link(target, link); err == nil {
			created++
		} else {
			continue
		}
		if _, _, err := confinedFile(notes, filepath.Base(link)); err == nil {
			t.Fatalf("confinedFile accepted link to reserved outside path %s", target)
		}
	}
	if created == 0 {
		t.Log("symlink and hardlink unsupported on this platform; traversal checks passed")
		return
	}
	docs, err := readWorldDocs(world, "notes", "notes")
	if err != nil {
		t.Fatalf("readWorldDocs: %v", err)
	}
	for _, d := range docs {
		if strings.Contains(d.Text, "RESERVED-OUTSIDE-SECRET") {
			t.Fatalf("readWorldDocs leaked reserved outside secret: %+v", d)
		}
	}
}

func TestSocialQueueRejectsLinkedInbox(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	inbox := filepath.Join(world, "social", "inbox")
	if err := os.RemoveAll(inbox); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, inbox); err != nil {
		t.Skip("symlink not permitted on this platform:", err)
	}
	err := doSocial([]string{"-dir", stateDir, "-world", world, "-from", "peer-a", "-text", "hello"})
	if err == nil {
		t.Fatal("queueing through a linked social inbox must be refused")
	}
	if entries, rerr := os.ReadDir(outside); rerr != nil || len(entries) != 0 {
		t.Fatalf("social queue wrote outside world: entries=%v err=%v", entries, rerr)
	}
}

func TestGoalAndMemoryRejectHaltedState(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	// Halt the organism via the same append-then-commit path as the runner.
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-add", "before halt"}); err != nil {
		t.Fatal(err)
	}
	// Append a Halted event directly using the CLI's lock/load helpers via resume
	// path is not exposed; use doGoal to verify normal path then write halt by
	// running simulate with a zero budget? Simpler: open store manually.
	p := &paths{dir: stateDir, world: world}
	cfg, st, s, _, err := loadWrite(p)
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg
	ev := core.Halted{Reason: core.HaltVeto}
	next, em, _ := session.New(cfg, st).Preview([]core.Event{ev})
	if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
		t.Fatal(err)
	}
	_ = next
	_ = s.Close()
	if err := doGoal([]string{"-dir", stateDir, "-world", world, "-add", "after halt"}); err == nil {
		t.Fatal("goal write while halted must be rejected")
	} else {
		var ue usageError
		if errors.As(err, &ue) {
			t.Fatalf("expected runtime error, got usage: %v", err)
		}
	}
	if err := doMemory([]string{"-dir", stateDir, "-world", world, "-add", "memo"}); err == nil {
		t.Fatal("memory write while halted must be rejected")
	}
}
