package core

import (
	"encoding/json"
	"fmt"
)

func Encode(e Event) (kind string, payload []byte, err error) {
	kind = e.Kind()
	payload, err = json.Marshal(e)
	if err != nil {
		return "", nil, fmt.Errorf("encode %s: %w", kind, err)
	}
	return kind, payload, nil
}

func Decode(kind string, payload []byte) (Event, error) {
	switch kind {
	case "Genesis":
		var v Genesis
		return v, json.Unmarshal(payload, &v)
	case "Tick":
		var v Tick
		return v, json.Unmarshal(payload, &v)
	case "Perceived":
		var v Perceived
		return v, json.Unmarshal(payload, &v)
	case "NovelIgnored":
		var v NovelIgnored
		return v, json.Unmarshal(payload, &v)
	case "EffectRequested":
		var v EffectRequested
		return v, json.Unmarshal(payload, &v)
	case "EffectPlanned":
		var v EffectPlanned
		return v, json.Unmarshal(payload, &v)
	case "EffectStarted":
		var v EffectStarted
		return v, json.Unmarshal(payload, &v)
	case "EffectDone":
		var v EffectDone
		return v, json.Unmarshal(payload, &v)
	case "OutcomeUnknown":
		var v OutcomeUnknown
		return v, json.Unmarshal(payload, &v)
	case "Wake":
		var v Wake
		return v, json.Unmarshal(payload, &v)
	case "Slept":
		var v Slept
		return v, json.Unmarshal(payload, &v)
	case "Committed":
		var v Committed
		return v, json.Unmarshal(payload, &v)
	case "CommitmentKept":
		var v CommitmentKept
		return v, json.Unmarshal(payload, &v)
	case "CommitmentBroken":
		var v CommitmentBroken
		return v, json.Unmarshal(payload, &v)
	case "GoalSet":
		var v GoalSet
		return v, json.Unmarshal(payload, &v)
	case "GoalRetired":
		var v GoalRetired
		return v, json.Unmarshal(payload, &v)
	case "Remembered":
		var v Remembered
		return v, json.Unmarshal(payload, &v)
	case "Forgotten":
		var v Forgotten
		return v, json.Unmarshal(payload, &v)
	case "Dreamed":
		var v Dreamed
		return v, json.Unmarshal(payload, &v)
	case "ParamTuned":
		var v ParamTuned
		return v, json.Unmarshal(payload, &v)
	case "Resume":
		var v Resume
		return v, json.Unmarshal(payload, &v)
	case "Halted":
		var v Halted
		return v, json.Unmarshal(payload, &v)
	case "Briefing":
		var v Briefing
		return v, json.Unmarshal(payload, &v)
	case "ResumeNote":
		var v ResumeNote
		return v, json.Unmarshal(payload, &v)
	case "Dead":
		var v Dead
		return v, json.Unmarshal(payload, &v)
	case "ClockJump":
		var v ClockJump
		return v, json.Unmarshal(payload, &v)
	case "LogTruncated":
		var v LogTruncated
		return v, json.Unmarshal(payload, &v)
	case "SegmentArchived":
		var v SegmentArchived
		return v, json.Unmarshal(payload, &v)
	case "BudgetTrip":
		var v BudgetTrip
		return v, json.Unmarshal(payload, &v)
	case "Degraded":
		var v Degraded
		return v, json.Unmarshal(payload, &v)
	case "Recovered":
		var v Recovered
		return v, json.Unmarshal(payload, &v)
	case "PredictionChecked":
		var v PredictionChecked
		return v, json.Unmarshal(payload, &v)
	case "ThinkRequested":
		var v ThinkRequested
		return v, json.Unmarshal(payload, &v)
	case "ThinkCompleted":
		var v ThinkCompleted
		return v, json.Unmarshal(payload, &v)
	case "ThinkFailed":
		var v ThinkFailed
		return v, json.Unmarshal(payload, &v)
	case "ThinkTimedOut":
		var v ThinkTimedOut
		return v, json.Unmarshal(payload, &v)
	case "HabitatAction":
		var v HabitatAction
		return v, json.Unmarshal(payload, &v)
	case "WorldResult":
		var v WorldResult
		return v, json.Unmarshal(payload, &v)
	case "PolicyDecision":
		var v PolicyDecision
		return v, json.Unmarshal(payload, &v)
	case "PlanSet":
		var v PlanSet
		return v, json.Unmarshal(payload, &v)
	case "PlanCleared":
		var v PlanCleared
		return v, json.Unmarshal(payload, &v)
	default:
		return nil, &UnknownKindError{Kind: kind}
	}
}

// UnknownKindError marks a well-formed record whose event kind this binary does
// not know. Callers (e.g. store tail recovery) must NOT treat it as a torn write:
// the record is durable data, only forward-incompatible.
type UnknownKindError struct{ Kind string }

func (e *UnknownKindError) Error() string { return fmt.Sprintf("unknown event kind %q", e.Kind) }
