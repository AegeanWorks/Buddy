package core_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"buddy/internal/core"
	"buddy/internal/habitat"
)

// Every event kind must survive Encode->Decode unchanged (codec completeness),
// and Decode must reject unknown kinds and malformed payloads.
func TestCodecRoundTripAllKinds(t *testing.T) {
	events := []core.Event{
		core.Genesis{OrganismID: "b", SoftIdentity: "curious", ConfigHash: "cfg"},
		core.Tick{Ts: 123, Dt: 456},
		core.Perceived{Source: "inbox", Hash: "h", Size: 9, IsNovel: true, Classification: "sensitive_unclassified"},
		core.Perceived{Source: "social", From: "peer-a", Hash: "h", Size: 9, IsNovel: true},
		core.NovelIgnored{Hash: "h", Salience: 0.25},
		core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal", KindName: "noticed", Delivery: core.DeliveryAsync},
		core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-message", KindName: "reply", To: "peer-a"},
		core.EffectPlanned{ID: "e-0123456789abcdef", Type: "write-journal", Path: "/p", ContentHash: "c"},
		core.EffectPlanned{ID: "e-0123456789abcdef", Type: "write-message", Path: "/m/p.json", ContentHash: "c", To: "peer-a"},
		core.EffectStarted{ID: "e-0123456789abcdef"},
		core.EffectDone{ID: "e-0123456789abcdef", OK: true, Path: "/p", Hash: "c", Reason: "ok"},
		core.EffectDone{ID: "e-0123456789abcdef", OK: true, Path: "/m/p.json", Hash: "c", Reason: "ok", Type: "write-message", To: "peer-a"},
		core.OutcomeUnknown{ID: "e-0123456789abcdef", Path: "/p", Reason: "outcome-unknown"},
		core.Wake{Cause: core.CauseScheduled},
		core.Slept{Energy: 0.9},
		core.Committed{Action: core.ActionNoticed, Target: "h", DeadlineS: 440},
		core.CommitmentKept{Action: core.ActionNoticed, Target: "h"},
		core.CommitmentBroken{Action: core.ActionSelf, Target: "self", Reason: "deadline"},
		core.GoalSet{ID: "g-1", Text: "rest well", Provenance: "operator", Mutability: core.GoalMutabilityFixed, Ts: 12},
		core.GoalRetired{ID: "g-1"},
		core.Remembered{ID: "m-1", Text: "the sky is blue", Provenance: "operator", Ts: 13},
		core.Forgotten{ID: "m-1"},
		core.Dreamed{Ts: 99, Refs: []core.Ref{{Hash: "h1", Seq: 2}, {Hash: "h2", Seq: 3}}},
		core.ParamTuned{Param: "notice_thr", From: 0.5, To: 0.6, Reason: "tempo-high", RatePerH: 60, Actions: 10, WindowS: 600, Clamped: true},
		core.Resume{Cause: core.CauseOperator},
		core.Halted{Reason: core.HaltCaps},
		core.Briefing{OrganismID: "b"},
		core.ResumeNote{Ts: 1, LastMode: core.ModeAsleep, TickCount: 3},
		core.Dead{Ts: 2, Reason: core.HaltSignal},
		core.ClockJump{Dt: 5},
		core.LogTruncated{BytesRemoved: 7, ResumedAtSeq: 4},
		core.SegmentArchived{Segment: "seg-1-9.log", FirstSeq: 1, LastSeq: 9, Records: 9},
		core.BudgetTrip{WorkMs: 900, BudgetMs: 500},
		core.Degraded{Level: 2, SinceMs: 10, Reason: "over-budget"},
		core.Recovered{Level: 1},
		core.PredictionChecked{Matched: true, Predicted: core.ActionSelf, Actual: core.ActionSelf, Reason: "action"},
		core.ThinkRequested{ID: "t-0123456789abcdef", RequestTick: 3, DeadlineMs: 15000, NextDueAwakeS: 300},
		core.ThinkCompleted{ID: "t-0123456789abcdef", Recommendation: core.LLMRecommendationSelf, Confidence: 0.75, Reason: core.LLMReasonIdleAlignment, Model: "local-model", PromptSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", InputTokens: 10, OutputTokens: 4, DurationMs: 20},
		core.ThinkFailed{ID: "t-0123456789abcdef", Failure: core.LLMFailureHTTP, Model: "local-model", DurationMs: 9},
		core.ThinkFailed{ID: "t-0123456789abcdef", Failure: core.LLMFailureSchema},
		core.ThinkTimedOut{ID: "t-0123456789abcdef"},
		core.HabitatAction{Action: habitat.ActionMove},
		core.HabitatAction{Action: habitat.ActionForage},
		core.HabitatAction{Action: habitat.ActionEat},
		core.Perceived{Source: core.WorldSourceWorkspace, Hash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", Size: 20, IsNovel: true},
		core.EffectRequested{ID: "e-0123456789abcdef", Type: core.WorldEffectRequest, KindName: "noticed", TaskHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		core.EffectPlanned{ID: "e-0123456789abcdef", Type: core.WorldEffectRequest, Path: "/w/workspace/requests/e-0123456789abcdef.json", ContentHash: "c", TaskHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		core.EffectDone{ID: "e-0123456789abcdef", OK: true, Path: "/w/workspace/requests/e-0123456789abcdef.json", Hash: "c", Reason: "ok", Type: core.WorldEffectRequest, TaskHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"},
		core.WorldResult{RequestID: "e-0123456789abcdef", TaskHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", OK: true, Code: "done"},
		core.WorldResult{RequestID: "e-0123456789abcdef", TaskHash: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", OK: false, Code: "busy"},
		core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationSelf, Action: core.LLMRecommendationSelf, Applied: true, Reason: core.PolicyReasonOK},
		core.PolicyDecision{ThinkID: "t-0123456789abcdef", Proposal: core.LLMRecommendationWait, Applied: false, Reason: core.PolicyReasonStale},
	}
	for _, in := range events {
		kind, payload, err := core.Encode(in)
		if err != nil {
			t.Fatalf("encode %T: %v", in, err)
		}
		out, err := core.Decode(kind, payload)
		if err != nil {
			t.Fatalf("decode %s: %v", kind, err)
		}
		if !reflect.DeepEqual(in, out) {
			t.Fatalf("%s roundtrip mismatch:\n in=%+v\nout=%+v", kind, in, out)
		}
	}
}

// Preview is memory-only: it must never appear in the encoded payload, and
// decoding keeps only the logged classification label.
func TestPerceivedPreviewNeverSerialized(t *testing.T) {
	in := core.Perceived{Source: "inbox", Hash: "h", Size: 3, IsNovel: true,
		Classification: "sensitive_unclassified", Preview: "password=secret"}
	kind, payload, err := core.Encode(in)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(payload), "password=secret") || strings.Contains(string(payload), "preview") {
		t.Fatalf("preview leaked into payload: %s", payload)
	}
	out, err := core.Decode(kind, payload)
	if err != nil {
		t.Fatal(err)
	}
	got := out.(core.Perceived)
	if got.Preview != "" || got.Classification != "sensitive_unclassified" {
		t.Fatalf("unexpected decoded Perceived: %+v", got)
	}
}

func TestDecodeRejectsUnknownAndMalformed(t *testing.T) {
	if _, err := core.Decode("NoSuchEvent", []byte(`{}`)); err == nil {
		t.Fatal("unknown kind must be rejected")
	} else {
		var unk *core.UnknownKindError
		if !errors.As(err, &unk) || unk.Kind != "NoSuchEvent" {
			t.Fatalf("unknown kind must be typed UnknownKindError, got %T %v", err, err)
		}
	}
	if _, err := core.Decode("Tick", []byte(`{not json`)); err == nil {
		t.Fatal("malformed payload must be rejected")
	}
}
