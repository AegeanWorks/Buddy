package ckernel_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func goTool(t *testing.T) string {
	t.Helper()
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	local := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "go", "bin", "go.exe")
	if _, err := os.Stat(local); err == nil {
		return local
	}
	t.Skip("go tool not found in PATH")
	return ""
}

// TestPureBackendParityGate runs the parity test against a CGO_ENABLED=0
// subprocess so the pure-Go backend is verified even when the main gate runs
// with cgo enabled.
func TestPureBackendParityGate(t *testing.T) {
	goBin := goTool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, goBin, "test", "-mod=readonly", "-count=1", "-v",
		"-run", "^(TestKernelMatchesGoReference|TestBackendMatchesBuildMode)$", ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("CGO_ENABLED=0 parity gate failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "ok") && !strings.Contains(string(out), "PASS") {
		t.Fatalf("unexpected pure parity output: %s", out)
	}
	if strings.Contains(string(out), "FAIL") {
		t.Fatalf("pure parity output reports failure: %s", out)
	}
	if !strings.Contains(string(out), "backend = pure") {
		t.Fatalf("pure subprocess did not report pure backend: %s", out)
	}
}
