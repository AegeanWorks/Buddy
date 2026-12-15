// Package perceive reads the world inbox safely: stat-first, capped, hashed,
// confined to the world directory (P9 + sandbox).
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

type fileSig struct {
	size  int64
	mtime int64
}

type Perceiver struct {
	world    string
	cfg      config.Config
	root     string             // resolved inbox root (EvalSymlinks once)
	sig      map[string]fileSig // name -> metadata signature when last hashed
	lastHash map[string]string  // name -> last emitted hash
	buf      []byte
}

func New(world string, cfg config.Config) *Perceiver {
	inbox := filepath.Join(world, "inbox")
	root := ""
	if r, err := filepath.EvalSymlinks(inbox); err == nil {
		root = r
	}
	return &Perceiver{
		world:    world,
		cfg:      cfg,
		root:     root,
		sig:      map[string]fileSig{},
		lastHash: map[string]string{},
		buf:      make([]byte, 32*1024),
	}
}

// Sense returns Perceived events for new/changed inbox files. It is stat-first:
// an unchanged file (same size+mtime as when it was last hashed) is skipped
// WITHOUT opening or hashing it, so steady-state cost is one ReadDir + stats per
// tick rather than hashing every file every 500ms. FilesPerScan bounds the number
// of entries EXAMINED (not just emitted), so an inbox of 10k files cannot make a
// tick unbounded.
func (p *Perceiver) Sense() []core.Event {
	inbox := filepath.Join(p.world, "inbox")
	entries, err := os.ReadDir(inbox)
	if err != nil {
		return nil
	}
	var out []core.Event
	examined := 0
	current := make(map[string]bool, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if examined >= p.cfg.FilesPerScan {
			break
		}
		examined++
		name := e.Name()
		current[name] = true

		info, err := e.Info()
		if err != nil {
			continue
		}
		if info.Size() > p.cfg.MaxBytesPerFile {
			continue
		}
		sig := fileSig{size: info.Size(), mtime: info.ModTime().UnixNano()}
		if prev, ok := p.sig[name]; ok && prev == sig {
			continue // unchanged since last hash: stat-only
		}
		full, ok := p.confine(inbox, name)
		if !ok {
			continue
		}
		h, err := p.hashFile(full)
		if err != nil {
			continue
		}
		p.sig[name] = sig
		if p.lastHash[name] == h {
			continue // metadata changed, content identical: nothing new to report
		}
		p.lastHash[name] = h
		out = append(out, core.Perceived{Source: "inbox", Hash: h, Size: info.Size(), IsNovel: true})
	}
	// Reap state for files that left the inbox so the maps stay bounded.
	for name := range p.sig {
		if !current[name] {
			delete(p.sig, name)
			delete(p.lastHash, name)
		}
	}
	return out
}

// confine resolves name within root and refuses escapes, symlinks, junctions, and
// reparse points. Lexical cleaning + Lstat + a real-path re-check against the
// resolved root, so a link cannot redirect a read outside the world.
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
	// reparse point is not a ModeSymlink but is still a redirect.
	if li.Mode()&os.ModeSymlink != 0 || !li.Mode().IsRegular() {
		return "", false
	}
	resolved, err := filepath.EvalSymlinks(cleaned)
	if err != nil {
		return "", false
	}
	resolvedRoot := p.root
	if resolvedRoot == "" {
		if resolvedRoot, err = filepath.EvalSymlinks(rootClean); err != nil {
			return "", false
		}
	}
	rrel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rrel == ".." || strings.HasPrefix(rrel, ".."+string(os.PathSeparator)) {
		return "", false
	}
	return cleaned, true
}

func (p *Perceiver) hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	var read int64
	for {
		n, err := f.Read(p.buf)
		if n > 0 {
			read += int64(n)
			if read > p.cfg.MaxBytesPerFile {
				return "", os.ErrInvalid
			}
			h.Write(p.buf[:n])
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
