package core_test

import (
	"reflect"
	"strings"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func TestSocialMessageProducesReply(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.OrganismID = "buddy-social"
	st, em, reqs := core.Reduce(cfg, st, []core.Event{
		core.Perceived{Source: "social", From: "peer-a", Hash: "h-social", Size: 5, IsNovel: true, Preview: "secret text"},
		core.Tick{Ts: 1000, Dt: int64(500e6)},
	})
	if st.SocialReceived != 1 || st.LastPeer != "peer-a" || st.LastPeerHash != "h-social" {
		t.Fatalf("social record not folded: received=%d last=%q hash=%q", st.SocialReceived, st.LastPeer, st.LastPeerHash)
	}
	if len(st.Peers) != 1 || st.Peers[0].ID != "peer-a" || st.Peers[0].Received != 1 {
		t.Fatalf("peer not recorded: %+v", st.Peers)
	}
	if st.PendingNotice != "" || st.PendingFrom != "" {
		t.Fatalf("pending notice/from not cleared after deliberate: %q/%q", st.PendingNotice, st.PendingFrom)
	}
	if len(reqs) != 1 {
		t.Fatalf("expected 1 reply effect, got %d: %+v", len(reqs), reqs)
	}
	req := reqs[0]
	if req.Type != "write-message" || req.KindName != "reply" || req.To != "peer-a" || !strings.HasPrefix(req.ID, "e-") {
		t.Fatalf("unexpected social reply request: %+v", req)
	}
	// The reply effect request itself is logged-only; the success EffectDone folds
	// social sent counts (not journal counts).
	done := core.EffectDone{ID: req.ID, OK: true, Type: "write-message", To: "peer-a", Hash: "reply-hash", Path: "out.json"}
	st, _, _ = core.Reduce(cfg, st, []core.Event{done})
	if st.SocialSent != 1 || st.JournalCount != 0 || len(st.JournalRefs) != 0 {
		t.Fatalf("write-message done folded wrong: sent=%d journals=%d refs=%d", st.SocialSent, st.JournalCount, len(st.JournalRefs))
	}
	if len(st.Peers) != 1 || st.Peers[0].Sent != 1 || st.Peers[0].Received != 1 {
		t.Fatalf("peer sent count not folded: %+v", st.Peers)
	}
	if !st.AppliedIDs[done.ID] {
		t.Fatal("reply effect done id not applied")
	}
	// The preview must never be emitted or folded into state/events.
	for _, e := range em {
		if p, ok := e.(core.Perceived); ok {
			t.Fatalf("preview-carrying Perceived must not be emitted: %+v", p)
		}
	}
}

func TestSocialPeerCapAndInvalidSender(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	var evs []core.Event
	for i := 0; i < core.PeerCap+4; i++ {
		evs = append(evs, core.Perceived{
			Source: "social", From: "peer-" + string(rune('a'+i)), Hash: "h" + string(rune('a'+i)),
		})
	}
	st, _, _ = core.Reduce(cfg, st, evs)
	if len(st.Peers) != core.PeerCap {
		t.Fatalf("peer table not capped: %d > %d", len(st.Peers), core.PeerCap)
	}
	firstWanted := "peer-" + string(rune('a'+4))
	if st.Peers[0].ID != firstWanted {
		t.Fatalf("oldest peers not evicted in order: first=%q want %q", st.Peers[0].ID, firstWanted)
	}
	if st.SocialReceived != uint64(core.PeerCap+4) {
		t.Fatalf("social received counter = %d", st.SocialReceived)
	}
	// Invalid/unsafe sender filenames normalize to the safe "unknown" peer.
	st2, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.Perceived{Source: "social", From: "../escape", Hash: "bad"},
	})
	if st2.LastPeer != "unknown" || len(st2.Peers) != 1 || st2.Peers[0].ID != "unknown" {
		t.Fatalf("invalid sender not normalized: last=%q peers=%+v", st2.LastPeer, st2.Peers)
	}
}

func TestSocialPendingFromClearedOnDeadline(t *testing.T) {
	cfg := config.Default()
	st := core.NewState()
	st.PendingNotice = "h-social"
	st.PendingFrom = "peer-a"
	st.CommitmentActive = true
	st.CommitmentAction = core.ActionNoticed
	st.CommitmentTarget = "h-social"
	st.CommitmentDeadlineS = 1
	st.AwakeSeconds = 2
	st, em, reqs := core.Reduce(cfg, st, []core.Event{core.Tick{Ts: 1, Dt: int64(500e6)}})
	if st.PendingNotice != "" || st.PendingFrom != "" {
		t.Fatalf("deadline did not clear pending notice/from: %q/%q", st.PendingNotice, st.PendingFrom)
	}
	broke := false
	for _, e := range em {
		if _, ok := e.(core.CommitmentBroken); ok {
			broke = true
		}
	}
	if !broke {
		t.Fatalf("deadline should emit CommitmentBroken, emitted=%v", em)
	}
	if len(reqs) != 0 {
		t.Fatalf("broken pending social notice must not emit a reply: %+v", reqs)
	}
}

// Legacy EffectDone records (no Type) remain journal completions; only explicit
// write-message completions count as social sends.
func TestEffectDoneTypeDispatch(t *testing.T) {
	cfg := config.Default()
	st, _, _ := core.Reduce(cfg, core.NewState(), []core.Event{
		core.EffectDone{ID: "e-0000000000000001", OK: true, Hash: "jh"},
	})
	if st.JournalCount != 1 || st.SocialSent != 0 {
		t.Fatalf("legacy done should be journal: journals=%d sent=%d", st.JournalCount, st.SocialSent)
	}
	if !reflect.DeepEqual(st.JournalRefs, []core.Ref{{Hash: "jh", Seq: 0}}) {
		t.Fatalf("journal ref not recorded: %+v", st.JournalRefs)
	}
}

func TestSocialCodecCarriesFromAndTypeWithoutPreview(t *testing.T) {
	p := core.Perceived{Source: "social", From: "peer-a", Hash: "h", Size: 4, IsNovel: true, Preview: "private message"}
	kind, payload, err := core.Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "private message") || strings.Contains(string(payload), "preview") {
		t.Fatalf("social preview leaked: %s", payload)
	}
	out, err := core.Decode(kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	got := out.(core.Perceived)
	if got.From != "peer-a" || got.Preview != "" || got.Source != "social" {
		t.Fatalf("social Perceived roundtrip mismatch: %+v", got)
	}
	done := core.EffectDone{ID: "e-0123456789abcdef", OK: true, Type: "write-message", To: "peer-a", Hash: "h"}
	dk, dp, err := core.Encode(done)
	if err != nil {
		t.Fatal(err)
	}
	dout, err := core.Decode(dk, dp)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(dout, done) {
		t.Fatalf("EffectDone social roundtrip mismatch: %+v", dout)
	}
}
