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

type responseWire struct {
	Schema         *int
	Recommendation *string
	Confidence     *float64
	Reason         *string
}

// ParseResponse strictly decodes one advisory (schema 1) model response. It
// accepts only a single JSON object with exactly the four lowercase schema
// fields, no duplicate keys, closed enum values, and a finite confidence in
// [0,1]. No prose, markdown, or free text is accepted, and no raw content is
// retained on error.
func ParseResponse(content string) (recommendation string, confidence float64, reason string, err error) {
	return parseResponse(content, false)
}

// ParseResponseFor decodes a response for the prompt schema in use: schema 1
// with the advisory vocabulary, or schema 2 (actionLoop) with the closed
// action-loop vocabulary (including body actions and hunger/world_task reasons).
func ParseResponseFor(content string, actionLoop bool) (recommendation string, confidence float64, reason string, err error) {
	return parseResponse(content, actionLoop)
}

func parseResponse(content string, actionLoop bool) (recommendation string, confidence float64, reason string, err error) {
	wantSchema := responseSchemaVersion
	if actionLoop {
		wantSchema = ActionLoopPromptVersion
	}
	if len(content) == 0 {
		return "", 0, "", errors.New("empty response content")
	}
	if len(content) > MaxResponseBytes {
		return "", 0, "", fmt.Errorf("response content exceeds %d bytes", MaxResponseBytes)
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || trimmed[0] != '{' {
		return "", 0, "", errors.New("response must be a single JSON object")
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	tok, err := dec.Token()
	if err != nil {
		return "", 0, "", fmt.Errorf("invalid response JSON: %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return "", 0, "", errors.New("response must be a single JSON object")
	}
	var wire responseWire
	seen := make(map[string]bool, 4)
	for dec.More() {
		ktok, kerr := dec.Token()
		if kerr != nil {
			return "", 0, "", fmt.Errorf("invalid response JSON: %w", kerr)
		}
		key, ok := ktok.(string)
		if !ok {
			return "", 0, "", errors.New("response object keys must be strings")
		}
		if seen[key] {
			return "", 0, "", fmt.Errorf("duplicate response field %q", key)
		}
		seen[key] = true
		var raw json.RawMessage
		if derr := dec.Decode(&raw); derr != nil {
			return "", 0, "", fmt.Errorf("invalid response JSON: %w", derr)
		}
		switch key {
		case "schema":
			var v *int
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return "", 0, "", fmt.Errorf("response schema must be %d", wantSchema)
			}
			wire.Schema = v
		case "recommendation":
			var v *string
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return "", 0, "", errors.New("invalid recommendation")
			}
			wire.Recommendation = v
		case "confidence":
			var v *float64
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return "", 0, "", errors.New("confidence must be a finite number in [0,1]")
			}
			wire.Confidence = v
		case "reason":
			var v *string
			if uerr := json.Unmarshal(raw, &v); uerr != nil || v == nil {
				return "", 0, "", errors.New("invalid reason")
			}
			wire.Reason = v
		default:
			return "", 0, "", fmt.Errorf("unknown response field %q", key)
		}
	}
	endTok, err := dec.Token()
	if err != nil {
		return "", 0, "", fmt.Errorf("invalid response JSON: %w", err)
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return "", 0, "", errors.New("invalid response JSON object")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", 0, "", errors.New("response has trailing data")
	}
	if len(seen) != 4 {
		return "", 0, "", errors.New("response is missing required fields")
	}
	if wire.Schema == nil || *wire.Schema != wantSchema {
		return "", 0, "", fmt.Errorf("response schema must be %d", wantSchema)
	}
	recOK := core.ValidAdvisoryRecommendation
	reasonOK := core.ValidAdvisoryReason
	if actionLoop {
		recOK = core.ValidLLMRecommendation
		reasonOK = core.ValidLLMReason
	}
	if wire.Recommendation == nil || !recOK(*wire.Recommendation) {
		return "", 0, "", errors.New("invalid recommendation")
	}
	if wire.Confidence == nil || math.IsNaN(*wire.Confidence) || math.IsInf(*wire.Confidence, 0) ||
		*wire.Confidence < 0 || *wire.Confidence > 1 {
		return "", 0, "", errors.New("confidence must be a finite number in [0,1]")
	}
	if wire.Reason == nil || !reasonOK(*wire.Reason) {
		return "", 0, "", errors.New("invalid reason")
	}
	return *wire.Recommendation, *wire.Confidence, *wire.Reason, nil
}
