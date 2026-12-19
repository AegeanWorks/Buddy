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
	Schema         *int     `json:"schema"`
	Recommendation *string  `json:"recommendation"`
	Confidence     *float64 `json:"confidence"`
	Reason         *string  `json:"reason"`
}

// ParseResponse strictly decodes one model response content string. It accepts
// only a single JSON object with exactly the four schema fields, closed enum
// values, and a finite confidence in [0,1]. No prose, markdown, or free text
// is accepted, and no raw content is retained on error.
func ParseResponse(content string) (recommendation string, confidence float64, reason string, err error) {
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
	dec.DisallowUnknownFields()
	var wire responseWire
	if err := dec.Decode(&wire); err != nil {
		return "", 0, "", fmt.Errorf("invalid response JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return "", 0, "", errors.New("response has trailing data")
	}
	if wire.Schema == nil || *wire.Schema != responseSchemaVersion {
		return "", 0, "", errors.New("response schema must be 1")
	}
	if wire.Recommendation == nil || !core.ValidLLMRecommendation(*wire.Recommendation) {
		return "", 0, "", errors.New("invalid recommendation")
	}
	if wire.Confidence == nil || math.IsNaN(*wire.Confidence) || math.IsInf(*wire.Confidence, 0) ||
		*wire.Confidence < 0 || *wire.Confidence > 1 {
		return "", 0, "", errors.New("confidence must be a finite number in [0,1]")
	}
	if wire.Reason == nil || !core.ValidLLMReason(*wire.Reason) {
		return "", 0, "", errors.New("invalid reason")
	}
	return *wire.Recommendation, *wire.Confidence, *wire.Reason, nil
}
