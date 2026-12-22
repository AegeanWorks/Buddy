package worldadapter

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"buddy/internal/core"
)

const (
	// SchemaVersion is the only workspace protocol envelope version accepted.
	SchemaVersion = 1
	// MaxEnvelopeBytes bounds any single task/result envelope read into memory.
	MaxEnvelopeBytes = 64 * 1024
)

// Task is a validated inbound workspace task envelope. Its fields are untrusted
// metadata that passed the closed token allowlist; only the task file's content
// hash is ever logged or sent back out.
type Task struct {
	ID  string
	Ref string
}

type taskWire struct {
	Schema int    `json:"schema"`
	ID     string `json:"id"`
	Ref    string `json:"ref,omitempty"`
}

type resultWire struct {
	Schema    int    `json:"schema"`
	RequestID string `json:"request_id"`
	TaskHash  string `json:"task_hash"`
	OK        *bool  `json:"ok"`
	Code      string `json:"code"`
}

type requestWire struct {
	Schema   int    `json:"schema"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	From     string `json:"from"`
	TaskHash string `json:"task_hash"`
	Ts       string `json:"ts"`
}

// validToken accepts [A-Za-z0-9][A-Za-z0-9._-]{0,max-1}.
func validToken(s string, max int) bool {
	if len(s) == 0 || len(s) > max {
		return false
	}
	c := s[0]
	if !isAlnum(c) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c = s[i]
		if isAlnum(c) || c == '.' || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

func isAlnum(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
}

func decodeStrict(raw []byte, dst any) error {
	if len(raw) == 0 {
		return fmt.Errorf("empty envelope")
	}
	if len(raw) > MaxEnvelopeBytes {
		return fmt.Errorf("envelope exceeds %d bytes", MaxEnvelopeBytes)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode envelope: %w", err)
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing data after envelope")
	}
	return nil
}

// ParseTask validates a strict task envelope: schema 1, safe token id, optional
// safe token ref, no unknown fields, no trailing data.
func ParseTask(raw []byte) (Task, error) {
	var w taskWire
	if err := decodeStrict(raw, &w); err != nil {
		return Task{}, err
	}
	if w.Schema != SchemaVersion {
		return Task{}, fmt.Errorf("unsupported task schema %d", w.Schema)
	}
	if !validToken(w.ID, 64) {
		return Task{}, fmt.Errorf("invalid task id")
	}
	if w.Ref != "" && !validToken(w.Ref, 128) {
		return Task{}, fmt.Errorf("invalid task ref")
	}
	return Task{ID: w.ID, Ref: w.Ref}, nil
}

// ParseResult validates a strict result envelope and returns the WorldResult
// event it describes. Every field must match the closed protocol shapes.
func ParseResult(raw []byte) (core.WorldResult, error) {
	var w resultWire
	if err := decodeStrict(raw, &w); err != nil {
		return core.WorldResult{}, err
	}
	if w.Schema != SchemaVersion {
		return core.WorldResult{}, fmt.Errorf("unsupported result schema %d", w.Schema)
	}
	if !core.ValidEffectID(w.RequestID) {
		return core.WorldResult{}, fmt.Errorf("invalid result request_id")
	}
	if !core.ValidTaskHash(w.TaskHash) {
		return core.WorldResult{}, fmt.Errorf("invalid result task_hash")
	}
	if w.OK == nil {
		return core.WorldResult{}, fmt.Errorf("result ok is required")
	}
	if !core.ValidWorldResultCode(w.Code) {
		return core.WorldResult{}, fmt.Errorf("invalid result code")
	}
	return core.WorldResult{RequestID: w.RequestID, TaskHash: w.TaskHash, OK: *w.OK, Code: w.Code}, nil
}

// RenderRequest renders the closed outbound workspace request envelope. Only
// validated effect ids, organism ids, task hashes and an RFC3339 timestamp can
// appear in the body; untrusted task text is never copied out.
func RenderRequest(req core.EffectRequested, from, ts string) (string, error) {
	if req.Type != core.WorldEffectRequest {
		return "", fmt.Errorf("unexpected effect type %q", req.Type)
	}
	if !core.ValidEffectID(req.ID) {
		return "", fmt.Errorf("invalid request id")
	}
	if !core.ValidTaskHash(req.TaskHash) {
		return "", fmt.Errorf("invalid task hash")
	}
	if !validToken(from, 64) {
		return "", fmt.Errorf("invalid organism id")
	}
	if ts == "" || len(ts) > 40 {
		return "", fmt.Errorf("invalid timestamp")
	}
	b, err := json.Marshal(requestWire{
		Schema:   SchemaVersion,
		Kind:     "workspace-request",
		ID:       req.ID,
		From:     from,
		TaskHash: req.TaskHash,
		Ts:       ts,
	})
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}
