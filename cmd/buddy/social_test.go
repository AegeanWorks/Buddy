package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSocialTextRejectsInvalidUTF8(t *testing.T) {
	if _, err := validateSocialText("bad\xfftext"); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("invalid UTF-8 social text error = %v", err)
	}
	if _, err := validateSocialText("valid message\nwith tab\t"); err != nil {
		t.Fatalf("valid UTF-8 social text rejected: %v", err)
	}
}

func TestSocialQueueRejectsUnreadableState(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "events.log"), []byte("garbage\nmore\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := doSocial([]string{"-dir", stateDir, "-world", world, "-from", "peer-a", "-text", "hello"}); err == nil {
		t.Fatal("doSocial must propagate a state load error")
	}
	entries, err := os.ReadDir(filepath.Join(world, "social", "inbox"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("unreadable state must not queue a message, entries=%v", entries)
	}
}

func TestSocialQueueAndSimulateReply(t *testing.T) {
	dir := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	world := filepath.Join(dir, "world")
	if err := doInit([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
	p := &paths{dir: stateDir, world: world}
	if err := doSocial([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatalf("listing empty social state: %v", err)
	}
	// Queue a message from a peer; enqueueing the same text is idempotent.
	if err := doSocial([]string{"-dir", stateDir, "-world", world, "-from", "peer-a", "-text", "hello buddy"}); err != nil {
		t.Fatal(err)
	}
	if err := doSocial([]string{"-dir", stateDir, "-world", world, "-from", "peer-a", "-text", "hello buddy"}); err != nil {
		t.Fatal(err)
	}
	inbox := filepath.Join(world, "social", "inbox")
	entries, err := os.ReadDir(inbox)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || !strings.HasPrefix(entries[0].Name(), "peer-a__") {
		t.Fatalf("expected one queued peer-a message, got %v", entries)
	}
	// Untrusted/invalid sender and control characters are rejected as usage.
	if err := doSocial([]string{"-dir", stateDir, "-world", world, "-from", "Bad Peer", "-text", "x"}); err == nil {
		t.Fatal("invalid sender must be rejected")
	} else {
		var ue usageError
		if !errors.As(err, &ue) {
			t.Fatalf("expected usageError, got %T: %v", err, err)
		}
	}
	if err := doSocial([]string{"-dir", stateDir, "-world", world, "-from", "peer-a", "-text", "bad\x01"}); err == nil {
		t.Fatal("control character in message text must be rejected")
	}
	// Drive the real runner: it senses the social message, notices it, and writes
	// a templated reply envelope to world/social/outbox.
	if err := doSimulate([]string{"-dir", stateDir, "-world", world, "-n", "2", "-dt", "500"}); err != nil {
		t.Fatal(err)
	}
	outbox := filepath.Join(world, "social", "outbox")
	outEntries, err := os.ReadDir(outbox)
	if err != nil {
		t.Fatal(err)
	}
	if len(outEntries) != 1 || !strings.HasSuffix(outEntries[0].Name(), ".json") {
		t.Fatalf("expected one outbound message, got %v", outEntries)
	}
	body, err := os.ReadFile(filepath.Join(outbox, outEntries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		From    string `json:"from"`
		To      string `json:"to"`
		Kind    string `json:"kind"`
		RefHash string `json:"ref_hash"`
		Ts      string `json:"ts"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("reply envelope invalid: %v (%s)", err, body)
	}
	if env.From == "" || env.To != "peer-a" || env.Kind != "reply-notice" || env.RefHash == "" || env.Ts == "" {
		t.Fatalf("unexpected reply envelope: %+v", env)
	}
	if strings.Contains(string(body), "hello buddy") {
		t.Fatal("outbound reply must not echo perceived message text")
	}
	_, st, _, err := readModel(p)
	if err != nil {
		t.Fatal(err)
	}
	if st.SocialReceived != 1 || st.SocialSent != 1 || st.LastPeer != "peer-a" {
		t.Fatalf("social state not folded: received=%d sent=%d last=%q", st.SocialReceived, st.SocialSent, st.LastPeer)
	}
	if len(st.Peers) != 1 || st.Peers[0].ID != "peer-a" || st.Peers[0].Received != 1 || st.Peers[0].Sent != 1 {
		t.Fatalf("peer counts not folded: %+v", st.Peers)
	}
	if st.JournalCount != 0 {
		t.Fatalf("social reply must not count as a journal: %d", st.JournalCount)
	}
	// Listing now shows the peer.
	if err := doSocial([]string{"-dir", stateDir, "-world", world}); err != nil {
		t.Fatal(err)
	}
}
