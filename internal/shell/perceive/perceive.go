// Package perceive reads the world inbox safely: stat-first, capped, hashed,
// confined to the world directory (P9 + sandbox).
package perceive

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/shell/nooverwrite"
)

type fileSig struct {
	size  int64
	mtime int64
}

type Perceiver struct {
	world     string
	worldRoot string // resolved world root (resolved lazily if world did not exist at New)
	subdir    string // relative channel dir (e.g. "inbox", "social/inbox")
	source    string // Perceived.Source label ("inbox" or "social")
	optional  bool   // missing channel dir is quiet (social); unsafe is still fail-closed
	cfg       config.Config
	root      string             // resolved channel root (revalidated each scan for root-swap fail-closed)
	sig       map[string]fileSig // name -> metadata signature when last hashed
	lastHash  map[string]string  // name -> last emitted hash
	buf       []byte
	scan      []byte // reusable overlap+chunk scratch for redaction scanning
	cursor    int    // rotation start for capped scans (fair progress)
}

// errTooLarge marks a file that exceeded MaxBytesPerFile while being read (it
// grew between stat and read): handled like a stat-detected oversize input.
var errTooLarge = errors.New("file exceeds max bytes per file")

// errParseBudget marks an ingest that exceeded the ParseMs budget while reading
// and scanning the file: confined, quarantined and halted like any caps breach.
var errParseBudget = errors.New("file exceeds parse_ms budget")

// errSwapped marks a path/descriptor identity change between confinement and
// open (a TOCTOU swap); treated like a refused entry (retry, never read).
var errSwapped = errors.New("file changed identity after confinement")

func New(world string, cfg config.Config) *Perceiver {
	return newChannel(world, cfg, "inbox", "inbox", false)
}

// NewSocial senses world/social/inbox for peer messages. The channel is
// optional (a missing directory is quiet), while a linked/non-directory channel
// still fails closed with HaltPerceive. Sender provenance comes from the
// filename prefix before "__" and is sanitized by core.NormalizePeer.
func NewSocial(world string, cfg config.Config) *Perceiver {
	return newChannel(world, cfg, filepath.Join("social", "inbox"), "social", true)
}

func newChannel(world string, cfg config.Config, subdir, source string, optional bool) *Perceiver {
	worldRoot := resolveWorldRoot(world)
	root := ""
	if worldRoot != "" {
		root = resolveChannelRootUnder(worldRoot, filepath.Join(world, subdir))
	}
	return &Perceiver{
		world:     world,
		worldRoot: worldRoot,
		subdir:    subdir,
		source:    source,
		optional:  optional,
		cfg:       cfg,
		root:      root,
		sig:       map[string]fileSig{},
		lastHash:  map[string]string{},
		buf:       make([]byte, 32*1024),
	}
}

func resolveWorldRoot(world string) string {
	w, err := filepath.EvalSymlinks(world)
	if err != nil {
		return ""
	}
	return w
}

// resolveChannelRootUnder resolves a channel directory confined under an
// already-resolved world root; returns "" when the channel is missing or a
// link/junction/non-directory.
func resolveChannelRootUnder(worldResolved, dir string) string {
	// Refuse a linked inbox root: it must be a real directory inside the world
	// (otherwise replacing world/inbox redirects perception elsewhere). POSIX
	// symlinks are caught by ModeSymlink; on Windows a junction reports
	// non-directory in Lstat, so the !IsDir clause rejects it too.
	if li, err := os.Lstat(dir); err == nil && li.Mode()&os.ModeSymlink == 0 && li.IsDir() {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			if rel, rerr := filepath.Rel(worldResolved, r); rerr == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				return r
			}
		}
	}
	return ""
}

// Sense returns Perceived events for new/changed inbox files. It is stat-first:
// an unchanged file (same size+mtime as when it was last hashed) is skipped
// WITHOUT opening or hashing it, so steady-state cost is one ReadDir + stats per
// tick rather than hashing every file every 500ms. FilesPerScan bounds the number
// of entries EXAMINED (not just emitted), so a large inbox cannot make a tick
// hash unboundedly; listing cost (os.ReadDir + the reap set) is still O(inbox).
func (p *Perceiver) Sense() []core.Event {
	inbox := filepath.Join(p.world, p.subdir)
	if p.cfg.FilesPerScan < 1 {
		return nil
	}
	if p.root != "" {
		wroot := p.worldRoot
		if wroot == "" {
			wroot = resolveWorldRoot(p.world)
			p.worldRoot = wroot
		}
		r := ""
		if wroot != "" {
			r = resolveChannelRootUnder(wroot, inbox)
		}
		if r == "" {
			if p.optional {
				if _, lerr := os.Lstat(inbox); os.IsNotExist(lerr) {
					p.root = ""
					return nil
				}
			}
			return []core.Event{core.Halted{Reason: core.HaltPerceive}}
		}
		if r != p.root {
			p.root = r
			p.sig = map[string]fileSig{}
			p.lastHash = map[string]string{}
		}
	}
	if p.root == "" {
		// Resolve lazily so a channel created after startup (e.g. inbox missing at
		// boot, then recreated before Resume) recovers without a process restart.
		// Missing (non-optional), linked/non-dir, and unexpected stat errors all
		// fail closed with a visible halt.
		li, err := os.Lstat(inbox)
		if err != nil {
			if p.optional && os.IsNotExist(err) {
				return nil
			}
			return []core.Event{core.Halted{Reason: core.HaltPerceive}}
		}
		if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
			return []core.Event{core.Halted{Reason: core.HaltPerceive}}
		}
		wroot := p.worldRoot
		if wroot == "" {
			wroot = resolveWorldRoot(p.world)
			p.worldRoot = wroot
		}
		r := ""
		if wroot != "" {
			r = resolveChannelRootUnder(wroot, inbox)
		}
		if r == "" {
			return []core.Event{core.Halted{Reason: core.HaltPerceive}}
		}
		p.root = r
	}
	channel := p.root
	entries, err := os.ReadDir(channel)
	if err != nil {
		if os.IsNotExist(err) && p.optional {
			p.root = ""
			return nil
		}
		// A required inbox (or a present channel that cannot be listed) must fail
		// closed: ticking blind is worse than a visible HaltPerceive.
		return []core.Event{core.Halted{Reason: core.HaltPerceive}}
	}
	var out []core.Event
	examined := 0
	capped := false
	// Fair rotation: a capped scan starts at a rotating cursor so files past the
	// first lexical batch are eventually examined instead of being starved.
	nFiles := len(entries)
	start := 0
	if nFiles > p.cfg.FilesPerScan {
		if p.cursor >= nFiles {
			p.cursor = 0
		}
		start = p.cursor
	} else {
		p.cursor = 0
	}
	// Existence set from ALL entries (not just examined ones) so a capped scan can
	// still reap deleted files without dropping state for unexamined survivors.
	current := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			current[e.Name()] = true
		}
	}
	rawReached := 0
	for k := 0; k < len(entries); k++ {
		// The cap bounds ENTRIES examined (dirs included), so a dir-heavy inbox
		// cannot make a tick walk the whole listing.
		if examined >= p.cfg.FilesPerScan {
			capped = true
			break
		}
		e := entries[(start+k)%len(entries)]
		examined++
		rawReached = k + 1
		if e.IsDir() {
			continue
		}
		name := e.Name()

		info, err := e.Info()
		if err != nil {
			// transient failure: drop cached state so a later tick retries
			delete(p.sig, name)
			delete(p.lastHash, name)
			continue
		}
		if info.Size() > p.cfg.MaxBytesPerFile {
			// Oversized input is quarantined (moved out of the inbox) and the scan
			// emits a caps halt, per the input-caps rule; it is never silently
			// skipped and never read. Confinement runs first so a swapped inbox
			// root or linked entry can never be renamed out of the world, and the
			// halt is emitted even if the move fails (fail closed: caps are still
			// enforced, and the file is retried on the next scan).
			if full, ok := p.confine(channel, name); ok && p.quarantine(full, name) {
				delete(p.sig, name)
				delete(p.lastHash, name)
			}
			out = append(out, core.Halted{Reason: core.HaltCaps})
			// Stop the scan at the halt: anything sensed after it would be folded
			// after Mode=Halt and ignored anyway. The cursor advances past this
			// entry (capped=true) so the next scan resumes after the offender.
			capped = true
			break
		}
		sig := fileSig{size: info.Size(), mtime: info.ModTime().UnixNano()}
		if prev, ok := p.sig[name]; ok && prev == sig {
			continue // unchanged since last hash: stat-only
		}
		full, ok := p.confine(channel, name)
		if !ok {
			delete(p.sig, name)
			delete(p.lastHash, name)
			continue
		}
		h, preview, sensitive, err := p.hashFile(full)
		if err != nil {
			delete(p.sig, name)
			delete(p.lastHash, name)
			if errors.Is(err, errTooLarge) || errors.Is(err, errParseBudget) {
				// Grew past the cap between stat and read, or exceeded the ParseMs
				// budget while ingesting: same caps path as a stat-detected oversize
				// file (quarantine + HaltCaps), not a silent retry.
				if p.quarantine(full, name) {
					delete(p.lastHash, name)
				}
				out = append(out, core.Halted{Reason: core.HaltCaps})
				capped = true
				break
			}
			continue
		}
		p.sig[name] = sig
		if p.lastHash[name] == h {
			continue // metadata changed, content identical: nothing new to report
		}
		p.lastHash[name] = h
		ev := core.Perceived{Source: p.source, Hash: h, Size: info.Size(), IsNovel: true, Preview: preview}
		if p.source == "social" {
			ev.From = socialSender(name)
		}
		if sensitive {
			ev.Classification = "sensitive_unclassified"
		}
		out = append(out, ev)
	}
	// Advance the cursor by the raw entry offset reached so the next capped scan
	// starts where this one stopped; a complete pass resets to the start.
	if capped {
		p.cursor = (start + rawReached) % nFiles
	} else {
		p.cursor = 0
	}
	// Reap state for files that left the inbox (absent from the full listing).
	// Existing-but-unexamined files are in current and keep their state.
	for name := range p.sig {
		if !current[name] {
			delete(p.sig, name)
			delete(p.lastHash, name)
		}
	}
	return out
}

// socialSender extracts the peer provenance from a social inbox filename
// "<peer>__<rest>"; malformed or invalid prefixes normalize to "unknown".
func socialSender(name string) string {
	if i := strings.Index(name, "__"); i > 0 {
		return core.NormalizePeer(name[:i])
	}
	return core.NormalizePeer("")
}

// confine resolves name within root and refuses escapes, symlinks, junctions, and
// reparse points. Lexical cleaning + Lstat + a real-path re-check against the
// resolved root, so a link cannot redirect a read outside the world.
// quarantine moves an already-confined oversized inbox file into
// world/quarantine/<name> (with a numeric suffix on name collision) so it stops
// being re-examined every scan. src must come from confine(). Returns true when
// the file was moved.
func sameQuarantineIdentity(pre os.FileInfo, cand string) bool {
	post, err := os.Lstat(cand)
	if err != nil || post.Mode()&os.ModeSymlink != 0 || !post.Mode().IsRegular() || !os.SameFile(pre, post) || hasMultipleLinks(cand) {
		return false
	}
	return true
}

func (p *Perceiver) quarantine(src, name string) bool {
	if !p.pathUnderRoot(src) {
		return false
	}
	qdir := filepath.Join(p.world, "quarantine")
	// Validate the quarantine root itself: never create or follow a link/junction
	// that could redirect the move outside the world. Lstat is re-checked after
	// any MkdirAll so a swap in the create path is still rejected.
	if _, err := os.Lstat(qdir); err != nil {
		if !os.IsNotExist(err) {
			return false
		}
		if mkErr := os.MkdirAll(qdir, 0o755); mkErr != nil {
			return false
		}
	}
	qi, err := os.Lstat(qdir)
	if err != nil || qi.Mode()&os.ModeSymlink != 0 || !qi.IsDir() {
		return false
	}
	qr, err := filepath.EvalSymlinks(qdir)
	if err != nil {
		return false
	}
	wr, err := filepath.EvalSymlinks(p.world)
	if err != nil {
		return false
	}
	if rel, rerr := filepath.Rel(wr, qr); rerr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	info, err := os.Lstat(src)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || hasMultipleLinks(src) {
		return false
	}
	// No-clobber move: hard-link src to the first non-existing candidate (link
	// fails if the candidate appeared concurrently), then unlink src. Falls back
	// to a checked rename only on filesystems without hard links.
	moved := false
	for i := 0; i < 1000 && !moved; i++ {
		cand := filepath.Join(qdir, name)
		if i > 0 {
			cand = filepath.Join(qdir, fmt.Sprintf("%s.%d", name, i))
		}
		if _, lerr := os.Lstat(cand); lerr == nil {
			continue
		} else if !os.IsNotExist(lerr) {
			return false
		}
		cur, cerr := os.Lstat(src)
		if cerr != nil || cur.Mode()&os.ModeSymlink != 0 || !cur.Mode().IsRegular() || !os.SameFile(info, cur) {
			return false
		}
		if merr := nooverwrite.Move(src, cand); merr == nil {
			if !sameQuarantineIdentity(info, cand) {
				_ = os.Remove(cand)
				return false
			}
			moved = true
			break
		} else if errors.Is(merr, os.ErrExist) || os.IsExist(merr) {
			continue
		}
		return false
	}
	if !moved {
		return false
	}
	// Durability of the quarantine entry (best effort; Windows lacks dir sync).
	if d, derr := os.Open(qdir); derr == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return true
}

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
	// A hard link is a regular file with a second name outside the world: refuse
	// multi-link files so a linked secret cannot be read through the inbox.
	if hasMultipleLinks(cleaned) {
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
	return resolved, true
}

func (p *Perceiver) pathUnderRoot(path string) bool {
	if p.root == "" {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(p.root, resolved)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// hashFile streams the content through SHA-256 and simultaneously builds a
// memory-only preview (capped + control chars stripped) for ingest redaction.
// The preview never enters the event log; only the classification label does.
func (p *Perceiver) hashFile(path string) (hash string, preview string, sensitive bool, err error) {
	if !p.pathUnderRoot(path) {
		return "", "", false, errSwapped
	}
	pre, err := os.Lstat(path)
	if err != nil {
		return "", "", false, err
	}
	if pre.Mode()&os.ModeSymlink != 0 || !pre.Mode().IsRegular() || hasMultipleLinks(path) {
		return "", "", false, errSwapped
	}
	f, err := os.Open(path)
	if err != nil {
		return "", "", false, err
	}
	defer f.Close()
	post, err := f.Stat()
	if err != nil {
		return "", "", false, err
	}
	if !post.Mode().IsRegular() || !os.SameFile(pre, post) || !p.pathUnderRoot(path) {
		return "", "", false, errSwapped
	}
	start := time.Now()
	budget := time.Duration(p.cfg.ParseMs) * time.Millisecond
	h := sha256.New()
	var read int64
	limit := p.cfg.MaxLineLen
	if limit <= 0 {
		limit = 4096
	}
	var raw []byte
	seenSensitive := false
	// Small overlap so a secret spanning two read chunks is still classified.
	overlap := []byte(nil)
	for {
		n, err := f.Read(p.buf)
		if n > 0 {
			read += int64(n)
			if read > p.cfg.MaxBytesPerFile {
				return "", "", false, errTooLarge
			}
			chunk := p.buf[:n]
			h.Write(chunk)
			if !seenSensitive {
				// Reuse one scratch buffer (overlap + chunk) instead of allocating a
				// file-sized stream of slices on every read.
				p.scan = append(p.scan[:0], overlap...)
				p.scan = append(p.scan, chunk...)
				scan := p.scan
				if sensitiveContent(scan) {
					seenSensitive = true
				}
				const keep = 4096
				if len(scan) > keep {
					overlap = append(overlap[:0], scan[len(scan)-keep:]...)
				} else {
					overlap = append(overlap[:0], scan...)
				}
			}
			if len(raw) < limit {
				need := limit - len(raw)
				if n < need {
					need = n
				}
				raw = append(raw, chunk[:need]...)
			}
		}
		if budget > 0 && time.Since(start) > budget {
			return "", "", false, errParseBudget
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", false, err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), sanitizePreview(raw), seenSensitive, nil
}

// sanitizePreview strips control characters (C0, DEL, C1/Cc and Unicode
// format/bidi controls; tab/newline/CR become spaces) from bytes for inspection
// without rendering raw binary input. Invalid UTF-8 bytes are kept unless they
// are C1 controls.
func sanitizePreview(b []byte) string {
	var out strings.Builder
	out.Grow(len(b))
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			c := b[i]
			i++
			if c < 0x80 || c > 0x9f {
				out.WriteByte(c)
			}
			continue
		}
		i += size
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			out.WriteByte(' ')
		case r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			// strip other control chars and Unicode format/bidi controls
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`AKIA[0-9A-Z]{16}`),
	regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY[ A-Z]*-----`),
	regexp.MustCompile(`gh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`sk-[A-Za-z0-9_-]{20,}`),
	regexp.MustCompile(`(?i)"?(password|passwd|secret|token|api[_-]?key)"?\s*[:=]\s*"?\S+`),
	regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`ASIA[0-9A-Z]{16}`),
}

var piiPattern = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

var extraSecretPatterns = []*regexp.Regexp{
	// Slack tokens.
	regexp.MustCompile(`xox[baprs]-[0-9A-Za-z-]{10,}`),
	// JWT compact serialization.
	regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`),
	// Google API key.
	regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`),
	// Stripe secret keys.
	regexp.MustCompile(`sk_(live|test)_[0-9A-Za-z]{16,}`),
	// Credentialed database/broker URLs.
	regexp.MustCompile(`(?i)(postgres|postgresql|mysql|mongodb|redis|amqp)://[^\s:/@]+:[^\s@/]+@`),
	// Bearer authorization tokens.
	regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{20,}`),
	// Credentialed HTTP(S)/generic URLs.
	regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s:/@]+:[^\s@/]+@`),
}

// sensitiveContent flags secret patterns and email-shaped PII. Ingest never
// trusts content; flagging is the minimum for "sensitive_unclassified". Cheap
// byte preconditions avoid running the regexes on ordinary text (the hot cold-
// ingest path), while the regexes still validate the full pattern when a marker
// appears. Content is normalized (invalid UTF-8 and Unicode Cf removed) before
// matching so split/obfuscated secrets are still flagged; the caller keeps a
// 4096-byte overlap so boundary-spanning markers are seen.
func sensitiveContent(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	b = normalizeRedactionBytes(b)
	if bytes.Contains(b, []byte("AKIA")) && secretPatterns[0].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("PRIVATE KEY")) && secretPatterns[1].Match(b) {
		return true
	}
	if (bytes.Contains(b, []byte("ghp_")) || bytes.Contains(b, []byte("gho_")) ||
		bytes.Contains(b, []byte("ghu_")) || bytes.Contains(b, []byte("ghs_")) ||
		bytes.Contains(b, []byte("ghr_"))) && secretPatterns[2].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("sk-")) && secretPatterns[3].Match(b) {
		return true
	}
	if bytes.ContainsAny(b, "=:") && secretPatterns[4].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("github_pat_")) && secretPatterns[5].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("ASIA")) && secretPatterns[6].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("xox")) && extraSecretPatterns[0].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("eyJ")) && extraSecretPatterns[1].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("AIza")) && extraSecretPatterns[2].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("sk_")) && extraSecretPatterns[3].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("://")) && extraSecretPatterns[4].Match(b) {
		return true
	}
	if bytes.Contains(b, []byte("://")) && extraSecretPatterns[6].Match(b) {
		return true
	}
	if containsFoldASCII(b, "bearer") && extraSecretPatterns[5].Match(b) {
		return true
	}
	return bytes.Contains(b, []byte("@")) && piiPattern.Match(b)
}

func containsFoldASCII(b []byte, needle string) bool {
	n := len(needle)
	if n == 0 || len(b) < n {
		return false
	}
	for i := 0; i <= len(b)-n; i++ {
		match := true
		for j := 0; j < n; j++ {
			c := b[i+j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != needle[j] {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
