package think

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"buddy/internal/core"
)

const responseSchemaVersion = 1

// ParsedResponse is the strict decoded result of one model response. Advisory
// schema 1 leaves Plan/GoalID empty; action-loop schema 3 may carry an optional
// bounded plan and goal binding.
type ParsedResponse struct {
	Recommendation string
	Confidence     float64
	Reason         string
	Plan           []string
	GoalID         string
}

// ParseResponse strictly decodes one advisory (schema 1) model response. It
// accepts only a single JSON object with exactly the four lowercase schema
// fields, no duplicate keys, closed enum values, and a finite confidence in
// [0,1]. No prose, markdown, or free text is accepted, and no raw content is
// retained on error.
func ParseResponse(content string) (recommendation string, confidence float64, reason string, err error) {
	resp, err := ParseResponseFull(content, false)
	if err != nil {
		return "", 0, "", err
	}
	return resp.Recommendation, resp.Confidence, resp.Reason, nil
}

// ParseResponseFor decodes a response for the prompt schema in use: schema 1
// with the advisory vocabulary, or schema 3 (actionLoop) with the closed
// action-loop vocabulary (body/effect intents, hunger/world_task reasons, and
// optional bounded plan/goal_id). It drops plan/goal_id; use ParseResponseFull
// to retain them.
func ParseResponseFor(content string, actionLoop bool) (recommendation string, confidence float64, reason string, err error) {
	resp, err := ParseResponseFull(content, actionLoop)
	if err != nil {
		return "", 0, "", err
	}
	return resp.Recommendation, resp.Confidence, resp.Reason, nil
}

// ParseResponseFull strictly decodes a response for the prompt schema in use
// and retains the optional action-loop plan and goal binding.
func ParseResponseFull(content string, actionLoop bool) (ParsedResponse, error) {
	wantSchema := responseSchemaVersion
	if actionLoop {
		wantSchema = ActionLoopPromptVersion
	}
	fail := func(msg string) (ParsedResponse, error) { return ParsedResponse{}, errors.New(msg) }
	failf := func(format string, args ...any) (ParsedResponse, error) {
		return ParsedResponse{}, fmt.Errorf(format, args...)
	}
	if len(content) == 0 {
		return fail("empty response content")
	}
	if len(content) > MaxResponseBytes {
		return failf("response content exceeds %d bytes", MaxResponseBytes)
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || trimmed[0] != '{' {
		return fail("response must be a single JSON object")
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return failf("invalid response JSON: %v", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fail("response must be a single JSON object")
	}
	var (
		schema         *int
		recommendation *string
		confidence     *float64
		reason         *string
		plan           []string
		planSeen       bool
		goalID         *string
	)
	seen := make(map[string]bool, 6)
	for dec.More() {
		ktok, kerr := dec.Token()
		if kerr != nil {
			return failf("invalid response JSON: %v", kerr)
		}
		key, ok := ktok.(string)
		if !ok {
			return fail("response object keys must be strings")
		}
		if seen[key] {
			return failf("duplicate response field %q", key)
		}
		seen[key] = true
		var raw json.RawMessage
		if derr := dec.Decode(&raw); derr != nil {
			return failf("invalid response JSON: %v", derr)
		}
		switch key {
		case "schema":
			var v *int
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return failf("response schema must be %d", wantSchema)
			}
			schema = v
		case "recommendation":
			var v *string
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return fail("invalid recommendation")
			}
			recommendation = v
		case "confidence":
			var v *float64
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return fail("confidence must be a finite number in [0,1]")
			}
			confidence = v
		case "reason":
			var v *string
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return fail("invalid reason")
			}
			reason = v
		case "plan":
			if !actionLoop {
				return failf("unknown response field %q", key)
			}
			if string(raw) == "null" {
				return fail("invalid plan")
			}
			var v []string
			if uerr := json.Unmarshal(raw, &v); uerr != nil {
				return fail("invalid plan")
			}
			plan = v
			planSeen = true
		case "goal_id":
			if !actionLoop {
				return failf("unknown response field %q", key)
			}
			var v *string
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return fail("invalid goal_id")
			}
			goalID = v
		default:
			return failf("unknown response field %q", key)
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return failf("invalid response JSON: %v", err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return fail("invalid response JSON object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fail("response has trailing data")
	}
	if schema == nil || recommendation == nil || confidence == nil || reason == nil {
		return fail("response is missing required fields")
	}
	if *schema != wantSchema {
		return failf("response schema must be %d", wantSchema)
	}
	recOK := core.ValidAdvisoryRecommendation
	reasonOK := core.ValidAdvisoryReason
	if actionLoop {
		recOK = core.ValidLLMRecommendation
		reasonOK = core.ValidLLMReason
	}
	if !recOK(*recommendation) {
		return fail("invalid recommendation")
	}
	if math.IsNaN(*confidence) || math.IsInf(*confidence, 0) || *confidence < 0 || *confidence > 1 {
		return fail("confidence must be a finite number in [0,1]")
	}
	if !reasonOK(*reason) {
		return fail("invalid reason")
	}
	if planSeen {
		if len(plan) == 0 || len(plan) > core.PlanMaxSteps {
			return fail("plan must have 1-4 steps")
		}
		for _, step := range plan {
			if !core.ValidPlanStep(step) {
				return fail("invalid plan step")
			}
		}
	}
	if goalID != nil && (!core.ValidOperatorID(*goalID) || *goalID == "") {
		return fail("invalid goal_id")
	}
	out := ParsedResponse{
		Recommendation: *recommendation,
		Confidence:     *confidence,
		Reason:         *reason,
		Plan:           plan,
	}
	if goalID != nil {
		out.GoalID = *goalID
	}
	return out, nil
}
