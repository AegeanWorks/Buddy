package effect

import (
	"crypto/sha256"
	"encoding/hex"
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

// ArtifactMatchesConfined is ArtifactMatches restricted to files directly inside
// world/journal. The path comes from the log (untrusted data), so reconciliation
// must not ReadFile an arbitrary location named by a log record.
func ArtifactMatchesConfined(world, path, contentHash string) bool {
	jdir := filepath.Join(world, "journal")
	rel, err := filepath.Rel(filepath.Clean(jdir), filepath.Clean(path))
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || filepath.Base(rel) != rel {
		return false
	}
	// The journal root itself must be a real directory under the resolved world
	// (a junctioned root would redirect the read outside).
	wReal, err := filepath.EvalSymlinks(filepath.Clean(world))
	if err != nil {
		return false
	}
	li, err := os.Lstat(jdir)
	if err != nil || li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
		return false
	}
	jReal, err := filepath.EvalSymlinks(jdir)
	if err != nil {
		return false
	}
	if jrel, jerr := filepath.Rel(wReal, jReal); jerr != nil || jrel == ".." || strings.HasPrefix(jrel, ".."+string(os.PathSeparator)) {
		return false
	}
	// The leaf must be a plain regular file (no symlink/reparse/hard-link redirect).
	fl, err := os.Lstat(path)
	if err != nil || fl.Mode()&os.ModeSymlink != 0 || !fl.Mode().IsRegular() {
		return false
	}
	if hasMultipleLinks(path) {
		return false // hard link: content could live outside the world
	}
	fReal, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	if frel, ferr := filepath.Rel(jReal, fReal); ferr != nil || frel == ".." || strings.HasPrefix(frel, ".."+string(os.PathSeparator)) {
		return false
	}
	return ArtifactMatches(path, contentHash)
}
