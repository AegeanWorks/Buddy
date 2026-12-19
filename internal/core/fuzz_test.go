package core_test

import (
	"fmt"
	"math"
	"reflect"
	"testing"

	"buddy/internal/config"
	"buddy/internal/core"
)

func fuzzEvents(data []byte) []core.Event {
	if len(data) > 2048 {
		data = data[:2048]
	}
	evs := make([]core.Event, 0, 64)
	for i := 0; i+3 < len(data) && len(evs) < 64; i += 4 {
		a := int64(data[i+1])
		b := data[i+2]
		c := data[i+3]
		id := fmt.Sprintf("e-%016x", b&0x7f)
		switch data[i] % 39 {
		case 0:
			evs = append(evs, core.Genesis{OrganismID: fmt.Sprintf("g%d", a%10), SoftIdentity: "fuzz"})
		case 1:
			evs = append(evs, core.Tick{Ts: a * 1000, Dt: (int64(b%4) - 1) * 1000 * int64(1e6)})
		case 2:
			src, from := "inbox", ""
			if c&1 == 1 {
				src, from = "social", fmt.Sprintf("peer-%d", a%5)
			} else if c&2 == 1 {
				src, from = "social", "../bad id"
			}
			evs = append(evs, core.Perceived{Source: src, From: from, Hash: fmt.Sprintf("h%d", a%16), IsNovel: b&1 == 1, Classification: map[bool]string{true: "sensitive_unclassified", false: ""}[c&4 == 4]})
		case 3:
			evs = append(evs, core.NovelIgnored{Hash: fmt.Sprintf("h%d", a%16), Salience: float64(b%10) / 10})
		case 4:
			kind := "noticed"
			if b&1 == 1 {
				kind = "self"
			}
			evs = append(evs, core.EffectRequested{ID: id, Type: "write-journal", KindName: kind})
		case 5:
			evs = append(evs, core.EffectDone{ID: id, OK: b&1 == 0, Hash: "jh"})
		case 6:
			evs = append(evs, core.Wake{Cause: core.Cause(b % 2)})
		case 7:
			evs = append(evs, core.Slept{Energy: float64(b%10) / 10})
		case 8:
			evs = append(evs, core.Committed{Action: core.Action(a % 4), Target: fmt.Sprintf("t%d", a%8), DeadlineS: float64(c)})
		case 9:
			evs = append(evs, core.CommitmentKept{Action: core.Action(a % 4), Target: fmt.Sprintf("t%d", a%8)})
		case 10:
			evs = append(evs, core.CommitmentBroken{Action: core.Action(a % 4), Target: fmt.Sprintf("t%d", a%8), Reason: "fuzz"})
		case 11:
			evs = append(evs, core.ParamTuned{Param: "notice_thr", From: 0.5, To: float64(b%10) / 10, Reason: "fuzz"})
		case 12:
			evs = append(evs, core.Halted{Reason: core.HaltReason(b % 10)})
		case 13:
			evs = append(evs, core.Resume{Cause: core.Cause(b % 2)})
		case 14:
			evs = append(evs, core.Degraded{Level: b % 5, Reason: "fuzz"})
		case 15:
			evs = append(evs, core.SegmentArchived{Segment: "seg-1-1.log", FirstSeq: 1, LastSeq: 1, Records: 1})
		case 16:
			evs = append(evs, core.GoalSet{ID: fmt.Sprintf("g-%d", a%8), Text: "goal", Provenance: "operator", Mutability: core.GoalMutabilityFixed})
		case 17:
			evs = append(evs, core.GoalRetired{ID: fmt.Sprintf("g-%d", a%8)})
		case 18:
			evs = append(evs, core.Dreamed{Ts: a, Refs: []core.Ref{{Hash: fmt.Sprintf("h%d", a%8), Seq: uint64(b)}}})
		case 19:
			evs = append(evs, core.EffectDone{ID: id, OK: b&1 == 0, Hash: "mh", Type: "write-message", To: fmt.Sprintf("peer-%d", a%5)})
		case 20:
			evs = append(evs, core.EffectRequested{ID: id, Type: "write-message", KindName: "reply", To: fmt.Sprintf("peer-%d", a%5)})
		case 21:
			evs = append(evs, core.Remembered{ID: fmt.Sprintf("m-%d", a%8), Text: "memory", Provenance: "operator"})
		case 22:
			evs = append(evs, core.Forgotten{ID: fmt.Sprintf("m-%d", a%8)})
		case 23:
			evs = append(evs, core.EffectPlanned{ID: id, Type: "write-journal", Path: "/p", ContentHash: "c"})
		case 24:
			evs = append(evs, core.EffectStarted{ID: id})
		case 25:
			evs = append(evs, core.OutcomeUnknown{ID: id, Path: "/p", Reason: "outcome-unknown"})
		case 26:
			evs = append(evs, core.Recovered{Level: b % 3})
		case 27:
			evs = append(evs, core.Briefing{OrganismID: fmt.Sprintf("g%d", a%10)})
		case 28:
			evs = append(evs, core.ResumeNote{Ts: a, TickCount: uint64(b)})
		case 29:
			evs = append(evs, core.Dead{Ts: a, Reason: core.HaltReason(b % 10)})
		case 30:
			evs = append(evs, core.ClockJump{Dt: a})
		case 31:
			evs = append(evs, core.LogTruncated{BytesRemoved: int64(b), ResumedAtSeq: uint64(c)})
		case 32:
			evs = append(evs, core.BudgetTrip{WorkMs: 900, BudgetMs: 500})
		case 33:
			evs = append(evs, core.PredictionChecked{Matched: b&1 == 0, Predicted: core.Action(a % 4), Actual: core.Action(c % 4), Reason: "fuzz"})
		case 34:
			evs = append(evs, core.Wake{Cause: core.Cause(c % 2)})
		case 35:
			evs = append(evs, core.ThinkRequested{ID: fmt.Sprintf("t-%016x", b&0x7f), RequestTick: uint64(c), DeadlineMs: 1000 + a%1000, NextDueAwakeS: float64(c % 100)})
		case 36:
			evs = append(evs, core.ThinkCompleted{ID: fmt.Sprintf("t-%016x", b&0x7f), Recommendation: core.LLMRecommendationWait, Confidence: float64(c%11) / 10, Reason: core.LLMReasonOther, Model: "fuzz", PromptSHA256: fmt.Sprintf("%064x", uint64(a)), InputTokens: int64(b), OutputTokens: int64(c), DurationMs: a})
		case 37:
			evs = append(evs, core.ThinkFailed{ID: fmt.Sprintf("t-%016x", b&0x7f), Failure: core.LLMFailureHTTP, Model: "fuzz", PromptSHA256: ""})
		case 38:
			evs = append(evs, core.ThinkTimedOut{ID: fmt.Sprintf("t-%016x", b&0x7f)})
		}
	}
	return evs
}

func checkStateInvariants(t *testing.T, st core.State, cfg config.Config) {
	t.Helper()
	if st.Mode > core.ModeHalt {
		t.Fatalf("invalid mode %d", st.Mode)
	}
	for name, v := range map[string]float64{
		"energy": st.Energy.Deficit, "curiosity": st.Curiosity.Deficit,
		"commit deadline": st.CommitmentDeadlineS,
	} {
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
			// deadline is awake-seconds, not [0,1]; only finiteness matters
			if name == "commit deadline" && !math.IsNaN(v) && !math.IsInf(v, 0) {
				continue
			}
			t.Fatalf("%s out of bounds/NaN: %v", name, v)
		}
	}
	if len(st.Seen) > cfg.SeenLRUCap || len(st.SeenOrder) > cfg.SeenLRUCap {
		t.Fatalf("seen LRU exceeds cap: %d/%d > %d", len(st.Seen), len(st.SeenOrder), cfg.SeenLRUCap)
	}
	if len(st.JournalRefs) > 3 {
		t.Fatalf("journal refs unbounded: %d", len(st.JournalRefs))
	}
	if len(st.AppliedIDs) > 256 || len(st.AppliedOrder) > 256 {
		t.Fatalf("applied IDs unbounded: %d/%d", len(st.AppliedIDs), len(st.AppliedOrder))
	}
	if !st.CommitmentActive && (st.CommitmentTarget != "" || st.CommitmentDeadlineS != 0) {
		t.Fatalf("inactive commitment has stale fields: %+v", st)
	}
	if len(st.Goals) > core.GoalCap {
		t.Fatalf("goals unbounded: %d > %d", len(st.Goals), core.GoalCap)
	}
	if len(st.LastDreamRefs) > 3 {
		t.Fatalf("last dream refs unbounded: %d", len(st.LastDreamRefs))
	}
	if math.IsNaN(st.NextDreamS) || math.IsInf(st.NextDreamS, 0) || st.NextDreamS < 0 {
		t.Fatalf("next dream threshold invalid: %v", st.NextDreamS)
	}
	if !core.StageValid(st.Stage) {
		t.Fatalf("invalid hierarchical stage %q", st.Stage)
	}
	if len(st.Peers) > core.PeerCap {
		t.Fatalf("peers unbounded: %d > %d", len(st.Peers), core.PeerCap)
	}
	if len(st.Memories) > core.MemoryCap {
		t.Fatalf("memories unbounded: %d > %d", len(st.Memories), core.MemoryCap)
	}
	if st.PendingNotice == "" && st.PendingFrom != "" {
		t.Fatalf("stale PendingFrom %q without pending notice", st.PendingFrom)
	}
	if st.PendingFrom != "" && !core.ValidPeerID(st.PendingFrom) {
		t.Fatalf("invalid PendingFrom %q", st.PendingFrom)
	}
	if st.LLM != nil {
		l := st.LLM
		if math.IsNaN(l.NextDueAwakeS) || math.IsInf(l.NextDueAwakeS, 0) || l.NextDueAwakeS < 0 {
			t.Fatalf("invalid LLM NextDueAwakeS=%v", l.NextDueAwakeS)
		}
		if l.Pending {
			if !core.ValidThinkID(l.PendingID) || l.DeadlineMs <= 0 {
				t.Fatalf("invalid pending LLM state: %+v", l)
			}
		} else if l.PendingID != "" || l.PendingTick != 0 || l.DeadlineMs != 0 {
			t.Fatalf("inactive LLM state has stale pending fields: %+v", l)
		}
		if l.LastRecommendation != "" && !core.ValidLLMRecommendation(l.LastRecommendation) {
			t.Fatalf("invalid LastRecommendation %q", l.LastRecommendation)
		}
		if math.IsNaN(l.LastConfidence) || math.IsInf(l.LastConfidence, 0) || l.LastConfidence < 0 || l.LastConfidence > 1 {
			t.Fatalf("invalid LastConfidence %v", l.LastConfidence)
		}
		if l.LastReason != "" && !core.ValidLLMReason(l.LastReason) {
			t.Fatalf("invalid LastReason %q", l.LastReason)
		}
		if !core.ValidLLMModel(l.LastModel) {
			t.Fatalf("invalid LastModel %q", l.LastModel)
		}
		if !core.ValidLLMPromptSHA256(l.LastPromptSHA256) {
			t.Fatalf("invalid LastPromptSHA256 %q", l.LastPromptSHA256)
		}
		if l.LastInputTokens < 0 || l.LastOutputTokens < 0 || l.LastDurationMs < 0 {
			t.Fatalf("negative LLM stats: %+v", l)
		}
	}
}

// Property: arbitrary event streams never panic, stay bounded/clamped, and
// reduce deterministically (same batch twice -> identical state).
func FuzzReduceArbitraryStream(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7})
	f.Add([]byte{1, 2, 2, 0, 1, 3, 3, 0})
	f.Add([]byte{2, 3, 4, 1, 1, 2, 2, 1})
	f.Add([]byte{35, 1, 2, 3, 36, 1, 2, 3, 37, 1, 2, 3, 38, 1, 2, 3})
	f.Fuzz(func(t *testing.T, data []byte) {
		cfg := config.Default()
		evs := fuzzEvents(data)
		st1, _, _ := core.Reduce(cfg, core.NewState(), evs)
		st2, _, _ := core.Reduce(cfg, core.NewState(), evs)
		if !reflect.DeepEqual(st1, st2) {
			t.Fatalf("reducer non-deterministic for %d events", len(evs))
		}
		checkStateInvariants(t, st1, cfg)
	})
}

// Decode must reject/handle arbitrary kind+payload without panicking.
func FuzzDecodeArbitraryPayload(f *testing.F) {
	f.Add("Tick", []byte(`{"ts":1,"dt":2}`))
	f.Add("Genesis", []byte(`{"organism_id":"x"}`))
	f.Add("unknown", []byte(`{}`))
	f.Add("Committed", []byte(`{"action":1,"target":"h","deadline_s":1}`))
	f.Fuzz(func(t *testing.T, kind string, payload []byte) {
		_, _ = core.Decode(kind, payload)
	})
}
