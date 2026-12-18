package run

import (
	"testing"

	"buddy/internal/core"
)

// The maxReqsPerTick violation has its own halt reason, distinct from input caps.
func TestReasonStringEffects(t *testing.T) {
	if got := reasonString(core.HaltEffects); got != "effects" {
		t.Fatalf("reasonString(HaltEffects) = %q, want %q", got, "effects")
	}
}
