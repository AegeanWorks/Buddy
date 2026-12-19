package core

// Memory is one persistent, operator-curated long-term memory note. Forgetting
// removes it from active state while the event log keeps the full history (the
// archive). Memories can never be created from perceived content; only the
// operator CLI appends Remembered/Forgotten.
type Memory struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	Provenance string `json:"provenance"`
	Ts         int64  `json:"ts,omitempty"`
}

const (
	// MemoryCap bounds active persistent memories (oldest evicted on overflow).
	MemoryCap = 32
)
