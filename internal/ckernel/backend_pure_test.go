//go:build !cgo

package ckernel_test

import (
	"testing"

	"buddy/internal/ckernel"
)

func TestBackendMatchesBuildMode(t *testing.T) {
	if got := ckernel.Backend(); got != "pure" {
		t.Fatalf("pure build selects backend %q, want pure", got)
	}
}
