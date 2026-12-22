package core_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

var banned = map[string]bool{
	"os": true, "net": true, "time": true, "math/rand": true, "math/rand/v2": true,
	"crypto/rand": true, "sync": true, "sync/atomic": true,
	"os/exec": true, "syscall": true, "net/http": true, "os/signal": true,
}

func findModuleRoot(t *testing.T) string {
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

func goBinary() string {
	if p, err := exec.LookPath("go"); err == nil {
		return p
	}
	if la := os.Getenv("LOCALAPPDATA"); la != "" {
		p := filepath.Join(la, "Programs", "go", "bin", "go.exe")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "go"
}

type pkg struct {
	ImportPath string
	Imports    []string
}

func TestCoreImportAllowlist(t *testing.T) {
	root := findModuleRoot(t)
	cmd := exec.Command(goBinary(), "list", "-mod=readonly", "-json",
		"./internal/core/...", "./internal/config/...",
		"./internal/drives/...", "./internal/attention/...", "./internal/machine/...",
		"./internal/hierarchy/...", "./internal/ckernel/...", "./internal/vectors/...",
		"./internal/retrieval/...", "./internal/habitat/...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list failed: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	checked := 0
	for dec.More() {
		var p pkg
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		checked++
		for _, imp := range p.Imports {
			if banned[imp] {
				t.Errorf("%s imports banned package %q", p.ImportPath, imp)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no packages checked")
	}
}

func TestNoHelperToCoreImport(t *testing.T) {
	root := findModuleRoot(t)
	cmd := exec.Command(goBinary(), "list", "-mod=readonly", "-json",
		"./internal/drives/...", "./internal/attention/...", "./internal/machine/...",
		"./internal/hierarchy/...", "./internal/ckernel/...", "./internal/vectors/...",
		"./internal/retrieval/...", "./internal/habitat/...")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		if strings.Contains(err.Error(), "matched no packages") || len(bytes.TrimSpace(out)) == 0 {
			t.Skip("helper packages not created yet")
		}
		t.Fatalf("go list failed: %v", err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for dec.More() {
		var p pkg
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		for _, imp := range p.Imports {
			if strings.HasSuffix(imp, "/internal/core") {
				t.Errorf("%s imports core (cycle risk)", p.ImportPath)
			}
		}
	}
}
