//go:build cgo

package ckernel_test

import (
	"testing"

	"buddy/internal/ckernel"
)

func TestBackendMatchesBuildMode(t *testing.T) {
	if got := ckernel.Backend(); got != "cgo" {
		t.Fatalf("cgo build selects backend %q, want cgo", got)
	}
}
