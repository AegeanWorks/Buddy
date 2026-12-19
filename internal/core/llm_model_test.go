package core_test

import (
	"strings"
	"testing"

	"buddy/internal/core"
)

func TestValidLLMModelRejectsFormatControlsAndInvalidUTF8(t *testing.T) {
	for _, good := range []string{"", "local-model", "provider/model.v1"} {
		if !core.ValidLLMModel(good) {
			t.Fatalf("valid model label %q rejected", good)
		}
	}
	bad := []string{
		"m\u202e",
		"m\u200b",
		"m\ufeff",
		"m\t",
		"m\n",
		string([]byte{'m', 0xff}),
		strings.Repeat("x", core.MaxLLMModelRunes+1),
	}
	for _, label := range bad {
		if core.ValidLLMModel(label) {
			t.Fatalf("invalid model label %q accepted", label)
		}
	}
}
