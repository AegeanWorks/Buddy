package core_test

import (
	"reflect"
	"testing"

	"buddy/internal/core"
)

// Every event kind must survive Encode->Decode unchanged (codec completeness),
// and Decode must reject unknown kinds and malformed payloads.
func TestCodecRoundTripAllKinds(t *testing.T) {
	events := []core.Event{
		core.Genesis{OrganismID: "b", SoftIdentity: "curious", ConfigHash: "cfg"},
		core.Tick{Ts: 123, Dt: 456},
		core.Perceived{Source: "inbox", Hash: "h", Size: 9, IsNovel: true},
		core.NovelIgnored{Hash: "h", Salience: 0.25},
		core.EffectRequested{ID: "e-0123456789abcdef", Type: "write-journal", KindName: "noticed"},
		core.EffectPlanned{ID: "e-0123456789abcdef", Type: "write-journal", Path: "/p", ContentHash: "c"},
		core.EffectDone{ID: "e-0123456789abcdef", OK: true, Path: "/p", Hash: "c", Reason: "ok"},
		core.Wake{Cause: core.CauseScheduled},
		core.Slept{Energy: 0.9},
		core.ParamTuned{Param: "notice_thr", From: 0.5, To: 0.6, Reason: "tempo-high", RatePerH: 60, Actions: 10, WindowS: 600, Clamped: true},
		core.Resume{Cause: core.CauseOperator},
		core.Halted{Reason: core.HaltCaps},
		core.Briefing{OrganismID: "b"},
		core.ResumeNote{Ts: 1, LastMode: core.ModeAsleep, TickCount: 3},
		core.Dead{Ts: 2, Reason: core.HaltSignal},
		core.ClockJump{Dt: 5},
		core.LogTruncated{BytesRemoved: 7, ResumedAtSeq: 4},
		core.PredictionChecked{Matched: true, Predicted: core.ActionSelf, Actual: core.ActionSelf, Reason: "action"},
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
			t.Errorf("%s roundtrip mismatch:\n in=%+v\nout=%+v", kind, in, out)
		}
	}
}

func TestDecodeRejectsUnknownAndMalformed(t *testing.T) {
	if _, err := core.Decode("NoSuchEvent", []byte(`{}`)); err == nil {
		t.Fatal("unknown kind must be rejected")
	}
	if _, err := core.Decode("Tick", []byte(`{not json`)); err == nil {
		t.Fatal("malformed payload must be rejected")
	}
}
