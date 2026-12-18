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

// ArtifactMatchesConfined is ArtifactCheck's boolean form: true only when the
// path is confined to world/journal AND its bytes hash to contentHash.
func ArtifactMatchesConfined(world, path, contentHash string) bool {
	m, _ := ArtifactCheck(world, path, contentHash)
	return m
}

// ArtifactCheck is ArtifactMatches restricted to files directly inside
// world/journal. The path comes from the log (untrusted data), so reconciliation
// must not ReadFile an arbitrary location named by a log record.
//
// denied is true when the path is REFUSED by confinement (outside the journal,
// linked/reparse, hard-linked, bad journal root) rather than merely missing or
// hash-mismatched: boot reconciliation maps a denial to HaltVeto and a missing/
// mismatched artifact to HaltAppend, mirroring the live effect path.
func ArtifactCheck(world, path, contentHash string) (matched, denied bool) {
	jdir := filepath.Join(world, "journal")
	// The journal root itself must be a real directory under the resolved world
	// (a junctioned root would redirect the read outside).
	wReal, err := filepath.EvalSymlinks(filepath.Clean(world))
	if err != nil {
		return false, true
	}
	li, err := os.Lstat(jdir)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false // no journal yet: ordinary orphan
		}
		return false, true
	}
	if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
		return false, true
	}
	jReal, err := filepath.EvalSymlinks(jdir)
	if err != nil {
		return false, true
	}
	if jrel, jerr := filepath.Rel(wReal, jReal); jerr != nil || jrel == ".." || strings.HasPrefix(jrel, ".."+string(os.PathSeparator)) {
		return false, true
	}
	// The leaf must be a DIRECT child of the journal dir. Plans may store either
	// the lexical directory or the resolved one, so check the resolved parent.
	clean := filepath.Clean(path)
	parentReal, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return false, true // parent missing/unresolvable: not a valid journal path
	}
	if !strings.EqualFold(parentReal, jReal) {
		return false, true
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
	if !strings.EqualFold(filepath.Dir(fReal), jReal) {
		return false, true
	}
	return ArtifactMatches(clean, contentHash), false
}
