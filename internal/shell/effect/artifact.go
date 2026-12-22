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

// ArtifactMatches reports whether path exists and its bytes hash to contentHash.
// Used by boot reconciliation to distinguish "effect ran" from "effect lost".
func ArtifactMatches(path, contentHash string) bool {
	// Stream the hash: the path comes from the log, so a large file at that path
	// must not be slurped whole into memory at boot.
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return hex.EncodeToString(h.Sum(nil)) == contentHash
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
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, true
	}
	return hex.EncodeToString(h.Sum(nil)) == contentHash, false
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
