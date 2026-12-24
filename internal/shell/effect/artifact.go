package effect

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// MaxArtifactBytes bounds the artifact size boot reconciliation will hash. Live
// effect bodies are at most a few hundred bytes; a larger file at an artifact
// path is a planted/foreign file and is treated as a mismatch without hashing
// it to completion (prevents a gigabyte file from blocking startup).
const MaxArtifactBytes = 64 * 1024

// hashArtifact streams f up to MaxArtifactBytes+1 bytes. ok=false means the
// file exceeds the cap (mismatch, never hashed to completion).
func hashArtifact(f *os.File) (digest string, ok bool, err error) {
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, MaxArtifactBytes+1))
	if err != nil {
		return "", false, err
	}
	if n > MaxArtifactBytes {
		return "", false, nil
	}
	return hex.EncodeToString(h.Sum(nil)), true, nil
}

// ArtifactMatches reports whether path exists and its bytes hash to contentHash.
// Used by boot reconciliation to distinguish "effect ran" from "effect lost".
// Hashing is bounded by MaxArtifactBytes so a planted large file cannot block
// boot.
func ArtifactMatches(path, contentHash string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	post, err := f.Stat()
	if err != nil || !post.Mode().IsRegular() || post.Size() > MaxArtifactBytes {
		return false
	}
	digest, ok, err := hashArtifact(f)
	return err == nil && ok && digest == contentHash
}

// ArtifactMatchesConfined is ArtifactCheck's boolean form: true only when the
// path is confined to world/journal or world/social/outbox AND its bytes hash to
// contentHash.
func ArtifactMatchesConfined(world, path, contentHash string) bool {
	m, _ := ArtifactCheck(world, path, contentHash)
	return m
}

var artifactDirs = [][]string{{"journal"}, {"social", "outbox"}}

func sameDir(a, b string) bool {
	rel, err := filepath.Rel(filepath.Clean(a), filepath.Clean(b))
	return err == nil && rel == "."
}

// ArtifactCheck is ArtifactMatches restricted to files directly inside one of
// the closed effect directories (world/journal or world/social/outbox). The path
// comes from the log (untrusted data), so reconciliation must not ReadFile an
// arbitrary location named by a log record.
//
// denied is true when the path is REFUSED by confinement (outside the allowed
// directories, linked/reparse, hard-linked, bad root) rather than merely missing
// or hash-mismatched: boot reconciliation maps a denial to HaltVeto and a
// missing/mismatched artifact to HaltAppend, mirroring the live effect path.
func ArtifactCheck(world, path, contentHash string) (matched, denied bool) {
	return ArtifactCheckWith(world, path, contentHash, nil)
}

// ArtifactCheckWith is ArtifactCheck with extra confined artifact directories
// (e.g. an active world adapter's request directory). The extra dirs are
// validated with the same link/junction/hard-link rules as the built-in dirs.
func ArtifactCheckWith(world, path, contentHash string, extraDirs [][]string) (matched, denied bool) {
	cleanWorld := filepath.Clean(world)
	wReal, err := filepath.EvalSymlinks(cleanWorld)
	if err != nil {
		return false, true
	}
	clean := filepath.Clean(path)
	dirs := make([][]string, 0, len(artifactDirs)+len(extraDirs))
	dirs = append(dirs, artifactDirs...)
	dirs = append(dirs, extraDirs...)
	for _, parts := range dirs {
		realDir, ok, bad := artifactDir(wReal, cleanWorld, parts)
		if bad {
			return false, true
		}
		if !ok {
			continue
		}
		parent := filepath.Dir(clean)
		lexDir := filepath.Join(append([]string{cleanWorld}, parts...)...)
		if !sameDir(parent, lexDir) && !sameDir(parent, realDir) {
			continue
		}
		parentReal, perr := filepath.EvalSymlinks(parent)
		if perr != nil || !sameDir(parentReal, realDir) {
			continue
		}
		// The leaf must be a plain regular file (no symlink/reparse/hard-link redirect).
		fl, err := os.Lstat(clean)
		if err != nil {
			if os.IsNotExist(err) {
				return false, false // missing artifact: ordinary orphan
			}
			return false, true
		}
		if fl.Mode()&os.ModeSymlink != 0 || !fl.Mode().IsRegular() {
			return false, true
		}
		if hasMultipleLinks(clean) {
			return false, true // hard link: content could live outside the world
		}
		fReal, err := filepath.EvalSymlinks(clean)
		if err != nil {
			return false, true
		}
		if !sameDir(filepath.Dir(fReal), realDir) {
			return false, true
		}
		return artifactMatchesChecked(clean, fl, contentHash)
	}
	// A missing allowed directory with a path under its lexical location is an
	// ordinary orphan (the artifact cannot exist yet), matching the pre-social
	// "no journal yet" behavior. Anything else outside the closed dirs is denied.
	for _, parts := range dirs {
		lexDir := filepath.Join(append([]string{cleanWorld}, parts...)...)
		realShell := filepath.Join(append([]string{wReal}, parts...)...)
		parent := filepath.Dir(clean)
		if strings.EqualFold(parent, lexDir) || strings.EqualFold(parent, realShell) {
			return false, false
		}
	}
	return false, true
}

// artifactMatchesChecked hashes an opened descriptor and re-validates that it is
// the same regular file observed by the pre-open Lstat, closing the swap window.
func artifactMatchesChecked(path string, pre os.FileInfo, contentHash string) (matched, denied bool) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false
		}
		return false, true
	}
	defer f.Close()
	post, err := f.Stat()
	if err != nil {
		return false, true
	}
	if !post.Mode().IsRegular() || pre == nil || !os.SameFile(pre, post) || hasMultipleLinks(path) {
		return false, true
	}
	if post.Size() > MaxArtifactBytes {
		// Oversize planted file: never hash it to completion; classify as a
		// plain mismatch (boot halts on the orphan) rather than a slow scan.
		return false, false
	}
	digest, ok, err := hashArtifact(f)
	if err != nil {
		return false, true
	}
	if !ok {
		return false, false
	}
	return digest == contentHash, false
}

// artifactDir validates a confined directory chain ("journal" or
// "social"/"outbox") under the resolved world. Returns the resolved directory,
// ok=false when a component is missing, or bad=true on any link/non-dir/escape.
func artifactDir(wReal, cleanWorld string, parts []string) (realDir string, ok, bad bool) {
	lex := cleanWorld
	resolved := wReal
	for _, part := range parts {
		lex = filepath.Join(lex, part)
		li, err := os.Lstat(lex)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return "", false, false
			}
			return "", false, true
		}
		if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
			return "", false, true
		}
		r, rerr := filepath.EvalSymlinks(lex)
		if rerr != nil {
			return "", false, true
		}
		rel, relErr := filepath.Rel(wReal, r)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
			return "", false, true
		}
		resolved = r
	}
	return resolved, true, false
}
