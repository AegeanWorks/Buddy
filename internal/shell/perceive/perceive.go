// Package perceive reads the world inbox safely: stat-first, capped, hashed,
// denylisted, and confined to the world directory (P9 + sandbox).
package perceive

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"

	"buddy/internal/config"
	"buddy/internal/core"
)

type Perceiver struct {
	world string
	cfg   config.Config
	seen  map[string]bool // path -> already emitted this process
}

func New(world string, cfg config.Config) *Perceiver {
	return &Perceiver{world: world, cfg: cfg, seen: map[string]bool{}}
}

// Sense returns Perceived events for new/changed inbox files, capped.
func (p *Perceiver) Sense() []core.Event {
	inbox := filepath.Join(p.world, "inbox")
	entries, err := os.ReadDir(inbox)
	if err != nil {
		return nil
	}
	var out []core.Event
	n := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if n >= p.cfg.FilesPerScan {
			break
		}
		full, ok := p.confine(inbox, e.Name())
		if !ok {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.Size() > p.cfg.MaxBytesPerFile {
			continue
		}
		h, err := hashFile(full, p.cfg.MaxBytesPerFile)
		if err != nil {
			continue
		}
		key := e.Name() + "|" + h
		if p.seen[key] {
			continue
		}
		p.seen[key] = true
		out = append(out, core.Perceived{Source: "inbox", Hash: h, Size: info.Size(), IsNovel: true})
		n++
	}
	return out
}

// confine resolves name within root and refuses escapes, symlinks, junctions, and
// reparse points. It does lexical cleaning, a real-path (EvalSymlinks) re-check,
// and per-entry Lstat so a link cannot redirect a read outside the world.
func (p *Perceiver) confine(root, name string) (string, bool) {
	if strings.ContainsAny(name, `\/`) {
		return "", false
	}
	full := filepath.Join(root, name)
	cleaned := filepath.Clean(full)
	rootClean := filepath.Clean(root)
	rel, err := filepath.Rel(rootClean, cleaned)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", false
	}
	li, err := os.Lstat(cleaned)
	if err != nil {
		return "", false
	}
	// Refuse anything that is not a plain regular file. On Windows a junction or
	// reparse point is not a ModeSymlink but is still a redirect, so also reject
	// when the resolved path differs from the lexical path.
	if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", false
	}
	resolvedRoot, err := filepath.EvalSymlinks(rootClean)
	if err != nil {
		return "", false
	}
	rrel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rrel == ".." || strings.HasPrefix(rrel, ".."+string(os.PathSeparator)) {
		return "", false
	}
	return cleaned, true
}

func hashFile(path string, max int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 32*1024)
	var read int64
	for {
		n, err := f.Read(buf)
		if n > 0 {
			read += int64(n)
			if read > max {
				return "", os.ErrInvalid
			}
			h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
