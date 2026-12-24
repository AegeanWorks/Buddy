package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"buddy/internal/bootrec"
	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/corpsecheck"
	"buddy/internal/habitat"
	"buddy/internal/health"
	"buddy/internal/narrative"
	"buddy/internal/retrieval"
	"buddy/internal/run"
	"buddy/internal/selfmodel"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/nooverwrite"
	"buddy/internal/shell/safety"
	"buddy/internal/shell/store"
	worldpkg "buddy/internal/shell/worldadapter"
)

// usageError marks invalid usage (bad flags/arguments): exit 2 with the usage
// text, not the generic runtime failure path (exit 1).
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return usageError{fmt.Sprintf(format, a...)} }

// hintError carries an operator-specific Fix line for the error triad.
type hintError struct {
	msg string
	fix string
}

func (e hintError) Error() string { return e.msg }

func hinted(err error, fix string) error {
	if err == nil {
		return nil
	}
	return hintError{msg: err.Error(), fix: fix}
}

// deadSealError explains how to recover from a sealed (Dead) state dir: start a
// fresh organism in the same dir (archiving the old log) or choose a new dir.
func deadSealError(p *paths) error {
	return hinted(
		fmt.Errorf("this organism is sealed (Dead); it cannot be resumed or run again"),
		fmt.Sprintf("start over with `buddy init -dir %s --force` (archives the sealed log and creates a fresh organism), or point -dir at a new directory", p.dir),
	)
}

// bootOrphanError reports a halt that boot reconciliation just created (a
// planned effect without its terminal record). The caller must NOT silently
// clear it in the same command; investigating first, a second `buddy resume`
// clears the persisted halt.
func bootOrphanError(res bootrec.Result) error {
	reason := "append"
	if res.Denied {
		reason = "veto"
	}
	n := res.Orphaned
	label := "orphaned effect(s)"
	if res.Unknown > 0 {
		reason = "unknown outcome"
		if res.Orphaned == 0 {
			n = res.Unknown
			label = "effect(s) with unknown outcome"
		} else {
			n = res.Orphaned + res.Unknown
			label = "orphaned/unknown-outcome effect(s)"
		}
	}
	parts := make([]string, 0, len(res.Orphans))
	for _, o := range res.Orphans {
		if o.Path != "" {
			parts = append(parts, fmt.Sprintf("%s (%s)", o.ID, o.Path))
		} else {
			parts = append(parts, o.ID)
		}
	}
	return hinted(
		fmt.Errorf("boot reconciliation halted the organism: %d %s: %s", n, label, strings.Join(parts, ", ")),
		fmt.Sprintf("investigate the missing/conflicting/denied journal artifact(s) first, then run `buddy resume` again (halt reason: %s)", reason),
	)
}

// errHelp is returned by parseArgs when -h/--help was requested; main exits 0
// (the per-command usage has already been printed to stdout).
var errHelp = errors.New("help requested")

// newFlagSet builds a subcommand FlagSet that reports help/usage errors back to
// parseArgs instead of calling os.Exit: help goes to stdout (exit 0) and flag
// errors become the standard usage-error triad (exit 2).
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

func printFlagUsage(fs *flag.FlagSet) {
	fmt.Fprintf(os.Stdout, "usage: buddy %s [flags]\n", fs.Name())
	prev := fs.Output()
	fs.SetOutput(os.Stdout)
	fs.PrintDefaults()
	fs.SetOutput(prev)
}

func main() {
	if len(os.Args) < 2 {
		usageErr()
		os.Exit(2)
	}
	cmd := os.Args[1]
	args := os.Args[2:]
	var err error
	switch cmd {
	case "init":
		err = doInit(args)
	case "status":
		err = doStatus(args)
	case "tail":
		err = doTail(args)
	case "simulate":
		err = doSimulate(args)
	case "run":
		err = doRun(args)
	case "resume":
		err = doResume(args)
	case "corpse-check":
		err = doCorpseCheck(args)
	case "self":
		err = doSelf(args)
	case "narrative":
		err = doNarrative(args)
	case "goal":
		err = doGoal(args)
	case "memory":
		err = doMemory(args)
	case "social":
		err = doSocial(args)
	case "recall":
		err = doRecall(args)
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprint(os.Stderr, cliError(fmt.Sprintf("unknown command %q", cmd), "no such subcommand exists.", "run `buddy --help` for the command list.", "usage", errorIDUsageUnknown)+"\n")
		usageErr()
		os.Exit(2)
	}
	if errors.Is(err, errHelp) {
		return
	}
	if err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			fmt.Fprint(os.Stderr, cliError(err.Error(), "invalid usage.", fmt.Sprintf("run `buddy %s -h` or `buddy --help` for the valid flags.", cmd), "usage", errorIDUsageInvalid)+"\n")
			usageErr()
			os.Exit(2)
		}
		fix := "inspect the message above, check -dir/-world paths and the log, then retry."
		var he hintError
		if errors.As(err, &he) {
			fix = he.fix
		}
		fmt.Fprint(os.Stderr, cliError(err.Error(), "the command could not complete as requested.", fix, "runtime", errorIDRuntime))
		os.Exit(1)
	}
}

// parseArgs parses flags and rejects stray positional arguments (typos like
// `run ticks 100` would otherwise silently become an indefinite run).
func parseArgs(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			printFlagUsage(fs)
			return errHelp
		}
		return usagef("%v", err)
	}
	if fs.NArg() != 0 {
		return usagef("unexpected arguments %v (flags use -name value)", fs.Args())
	}
	return nil
}

const (
	errorIDUsageUnknown = "usage.unknown_command"
	errorIDUsageInvalid = "usage.invalid"
	errorIDRuntime      = "runtime.failed"
)

func cliError(head, why, fix, class, id string) string {
	return fmt.Sprintf("error: %s\nWhy: %s\nFix: %s\nClass: %s\nID: %s\n", head, why, fix, class, id)
}

// usageErr writes usage to stderr for error paths; usage() stays on stdout for --help.
func usageErr() { fmt.Fprint(os.Stderr, usageText) }

const usageText = `buddy <command> [flags]

  init       create state dir, genesis, world dirs, seed notes (--force archives an existing log and
             adapter world state unless -keep-world;
             -llm enables advisory thinking with -llm-every-s, -llm-timeout-ms, -llm-allow-remote;
             -llm-action-loop lets model advice choose closed actions (requires -llm);
             -habitat enables the minimal deterministic two-place habitat world;
             -world-adapter workspace|http enables an external world adapter;
             -world-allow-remote allows a non-loopback HTTPS http endpoint;
             -world-timeout-ms sets the http request timeout (0 = default))
  run        the living tick (-ticks N stops resumable; Ctrl-C or state/kill seals Dead;
             LLM-enabled organisms require BUDDY_LLM_URL + BUDDY_LLM_MODEL[/BUDDY_LLM_API_KEY])
  resume     operator exit from Halt (clears Halt/degradation; cannot revive sealed Dead)
  status     liveness verdict + folded state (one human signal first)
  tail       last N log records (seq + kind + payload)
  self       deterministic self-record + forward forecast
  narrative  citation-backed self-story
  goal       list / add / retire persistent operator goals (-add, -retire, -id, -mutability)
  memory     list / remember / forget persistent operator memories (-add, -forget, -id)
  social     list peers / queue an incoming peer message (-from, -text)
  recall     rank memories by recency + substring + vector similarity (-q, -n)
  simulate   run N synthetic ticks (real runner, fake clock; refuses LLM-enabled configs)
  corpse-check  liveness gate (live/dead/metronome + drive ablation); -log for a real run

flags: -dir <state dir> (default "state"), -world <world dir> (default "world")
`

func usage() { fmt.Print(usageText) }

func eventsPath(dir string) string { return filepath.Join(dir, "events.log") }

// requireInitialized rejects write commands on a missing state dir BEFORE the
// lock/store open would create the directory and an empty events.log.
func requireInitialized(p *paths) error {
	if !store.HasLog(p.dir) {
		return fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir)
	}
	return nil
}

type paths struct {
	dir   string
	world string
}

func addPathFlags(fs *flag.FlagSet) *paths {
	p := &paths{}
	fs.StringVar(&p.dir, "dir", "state", "state directory")
	fs.StringVar(&p.world, "world", "world", "world directory")
	return p
}

// effectiveInterval resolves the run-loop cadence: default 500 ms, clamped to
// the immutable config's tick_cap_per_sec (the max processed ticks/s) so a small
// -interval coalesces instead of exceeding the cap.
func effectiveInterval(cfg config.Config, requested time.Duration) time.Duration {
	if requested <= 0 {
		requested = 500 * time.Millisecond
	}
	if cfg.TickCapPerSec > 0 {
		if min := time.Second / time.Duration(cfg.TickCapPerSec); requested < min {
			return min
		}
	}
	return requested
}

// seedWorldNotes writes the first-run notes into world/notes (never inbox), so
// the seed material does not fire back-to-back notices. Existing files are left
// untouched so a re-run or pre-populated notes/ is not clobbered.
func seedWorldNotesTracked(world, orgID, softIdentity string, n int) ([]string, error) {
	notes, err := confinedCreateDir(world, "notes")
	if err != nil {
		return nil, err
	}
	if entries, rerr := os.ReadDir(notes); rerr == nil {
		for _, e := range entries {
			name := e.Name()
			if !strings.HasPrefix(name, ".seed-") || !strings.HasSuffix(name, ".tmp") {
				continue
			}
			if _, _, cerr := confinedFile(notes, name); cerr != nil {
				return nil, cerr
			}
			if err := os.Remove(filepath.Join(notes, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
	}
	created := make([]string, 0, n+1)
	rollback := func() {
		for _, p := range created {
			_ = os.Remove(p)
		}
		if len(created) > 0 {
			_ = syncDirPath(notes)
		}
	}
	writeIfAbsent := func(name, content string) error {
		p := filepath.Join(notes, name)
		if li, err := os.Lstat(p); err == nil {
			if _, _, cerr := confinedFile(notes, name); cerr != nil {
				return cerr
			}
			if li.Size() == 0 {
				return fmt.Errorf("existing seed note %s is empty; remove it and retry init", name)
			}
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		tmp, err := os.CreateTemp(notes, ".seed-*.tmp")
		if err != nil {
			return err
		}
		tmpName := tmp.Name()
		defer func() { _ = os.Remove(tmpName) }()
		if _, err := io.WriteString(tmp, content); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		if err := nooverwrite.Move(tmpName, p); err != nil {
			if errors.Is(err, os.ErrExist) || os.IsExist(err) {
				li, lerr := os.Lstat(p)
				if lerr != nil {
					return err
				}
				if li.Size() == 0 {
					return fmt.Errorf("existing seed note %s is empty; remove it and retry init", name)
				}
				_, _, cerr := confinedFile(notes, name)
				return cerr
			}
			return err
		}
		created = append(created, p)
		return nil
	}
	for i := 1; i <= n; i++ {
		if err := writeIfAbsent(fmt.Sprintf("note-%d.md", i),
			fmt.Sprintf("first-run note %d of %d for %s\n", i, n, softIdentity)); err != nil {
			rollback()
			return nil, err
		}
	}
	if err := writeIfAbsent("self.md", fmt.Sprintf("# self\norganism_id: %s\nsoft_identity: %s\n", orgID, softIdentity)); err != nil {
		rollback()
		return nil, err
	}
	if err := syncDirPath(notes); err != nil {
		rollback()
		return nil, err
	}
	return created, nil
}

func seedWorldNotes(world, orgID, softIdentity string, n int) error {
	_, err := seedWorldNotesTracked(world, orgID, softIdentity, n)
	return err
}

func syncDirPath(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	serr := d.Sync()
	cerr := d.Close()
	if runtime.GOOS == "windows" {
		return nil
	}
	if serr != nil {
		return serr
	}
	return cerr
}

func inspectExistingOrganism(p *paths) (bool, error) {
	if _, err := os.Stat(store.SnapshotPath(p.dir)); err == nil {
		return true, nil
	} else if !os.IsNotExist(err) {
		return false, err
	}
	archs, err := store.ListArchives(p.dir)
	if err != nil {
		return false, err
	}
	if len(archs) > 0 {
		return true, nil
	}
	path := eventsPath(p.dir)
	valid, err := store.FirstRecordValid(path)
	if err != nil {
		return false, err
	}
	if valid {
		return true, nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if fi.Size() == 0 {
		return false, nil
	}
	res, err := store.ReadFile(path, store.Base{})
	if err != nil {
		return false, fmt.Errorf("existing events log is corrupt: %w", err)
	}
	return len(res.Records) > 0, nil
}

// repairTornInitLog restores the documented init recovery for an events-only
// organism whose log has a torn/corrupt tail: Open cuts the tail and init logs
// the sanctioned LogTruncated record. Snapshot/archive organisms stay
// side-effect free on repeat init (matching the prior early-return behavior).
func repairTornInitLog(p *paths) error {
	if _, err := os.Stat(store.SnapshotPath(p.dir)); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	archs, err := store.ListArchives(p.dir)
	if err != nil {
		return err
	}
	if len(archs) > 0 {
		return nil
	}
	needs, err := store.TailNeedsRepair(eventsPath(p.dir))
	if err != nil || !needs {
		return err
	}
	s, evs, err := store.Open(eventsPath(p.dir))
	if err != nil {
		return err
	}
	defer s.Close()
	if len(evs) == 0 {
		return nil
	}
	if removed := s.TruncatedBytes(); removed > 0 {
		ev := core.LogTruncated{BytesRemoved: removed, ResumedAtSeq: s.LastSeq() + 1}
		if err := s.AppendGroup([]core.Event{ev}, nil, true); err != nil {
			return err
		}
	}
	return nil
}

// adapterLayoutCleanupDirs extends the rollback cleanup list with the
// configured adapter's state roots that do not exist yet, so a partially
// created fresh layout is removed even when no prior adapter state dir existed
// to archive. Pre-existing dirs (archived or kept via -keep-world) are left
// to the archive/restore path.
func adapterLayoutCleanupDirs(cfg config.Config, world string, moved []string) ([]string, error) {
	for _, parts := range worldpkg.StateDirsFor(cfg) {
		validParts := len(parts) > 0
		for _, part := range parts {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
				validParts = false
			}
		}
		if !validParts {
			return nil, fmt.Errorf("invalid adapter state dir parts %v", parts)
		}
		dir := filepath.Join(append([]string{world}, parts...)...)
		tracked := false
		for _, m := range moved {
			if m == dir {
				tracked = true
				break
			}
		}
		if tracked {
			continue
		}
		if _, lerr := os.Lstat(dir); os.IsNotExist(lerr) {
			moved = append(moved, dir)
		}
	}
	return moved, nil
}

func doInit(args []string) error {
	fs := newFlagSet("init")
	p := addPathFlags(fs)
	force := fs.Bool("force", false, "archive the existing log and start a fresh organism")
	llm := fs.Bool("llm", false, "enable the optional advisory LLM think organ")
	llmEvery := fs.Float64("llm-every-s", config.DefaultLLMThinkEveryS, "awake seconds between LLM think requests (with -llm)")
	llmTimeout := fs.Int("llm-timeout-ms", config.DefaultLLMTimeoutMs, "LLM request timeout in milliseconds (with -llm)")
	llmRemote := fs.Bool("llm-allow-remote", false, "allow a non-loopback HTTPS LLM endpoint (with -llm)")
	llmActionLoop := fs.Bool("llm-action-loop", false, "let model advice choose among closed actions (with -llm)")
	habitat := fs.Bool("habitat", false, "enable the minimal deterministic habitat world")
	worldAdapter := fs.String("world-adapter", "", "enable an external world adapter (\"\", \"workspace\" or \"http\")")
	worldAllowRemote := fs.Bool("world-allow-remote", false, "allow a non-loopback HTTPS endpoint for the http world adapter")
	worldTimeout := fs.Int("world-timeout-ms", 0, "http world adapter request timeout in ms (0 = default)")
	keepWorld := fs.Bool("keep-world", false, "with --force, keep existing adapter world state instead of archiving it (requires --force and -world-adapter)")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *keepWorld && !*force {
		return usagef("-keep-world requires --force")
	}
	if *keepWorld && *worldAdapter == "" {
		return usagef("-keep-world requires -world-adapter")
	}
	llmFlagSet := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "llm-every-s", "llm-timeout-ms", "llm-allow-remote", "llm-action-loop":
			llmFlagSet = true
		}
	})
	if !*llm && llmFlagSet {
		return usagef("llm init flags require -llm")
	}
	if (*worldAllowRemote || *worldTimeout != 0) && *worldAdapter != config.WorldAdapterHTTP {
		return usagef("-world-allow-remote and -world-timeout-ms require -world-adapter http")
	}
	// Only an effective non-default world-adapter selection counts as a config
	// change for the immutable-config refusal; `-world-adapter ""` is a no-op.
	worldSel := *worldAdapter != ""
	cfg := config.Default()
	if *llm {
		cfg.LLMEnabled = true
		cfg.LLMThinkEveryS = *llmEvery
		cfg.LLMTimeoutMs = *llmTimeout
		cfg.LLMAllowRemote = *llmRemote
		cfg.LLMActionLoop = *llmActionLoop
	}
	if *habitat {
		cfg.HabitatEnabled = true
	}
	if *worldAdapter != "" {
		cfg.WorldAdapter = *worldAdapter
		cfg.WorldAllowRemote = *worldAllowRemote
		cfg.WorldTimeoutMs = *worldTimeout
	}
	if err := cfg.Validate(); err != nil {
		return usagef("invalid config: %v", err)
	}
	cfgHash, err := cfg.Hash()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return err
	}
	// Serialize concurrent inits: two processes must not both append seq-1 Genesis.
	lock, lerr := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if lerr != nil {
		return lerr
	}
	defer lock.Release()
	if !*force {
		existing, ierr := inspectExistingOrganism(p)
		if ierr != nil {
			return ierr
		}
		if existing {
			if *llm || llmFlagSet || *habitat || worldSel {
				kinds := make([]string, 0, 3)
				if *llm || llmFlagSet {
					kinds = append(kinds, "LLM")
				}
				if *habitat {
					kinds = append(kinds, "habitat")
				}
				if worldSel {
					kinds = append(kinds, "world adapter")
				}
				kind := strings.Join(kinds, "/")
				return hinted(
					fmt.Errorf("organism in %s is already initialized; %s config is immutable and cannot be enabled on an existing organism", p.dir, kind),
					fmt.Sprintf("use `buddy init -dir %s --force` to archive the existing organism and create a fresh one, or choose a new -dir", p.dir),
				)
			}
			if rerr := repairTornInitLog(p); rerr != nil {
				return rerr
			}
			fmt.Println("already initialized")
			return nil
		}
	}
	killPath := filepath.Join(p.dir, "kill")
	if fi, kerr := os.Lstat(killPath); kerr == nil {
		if !fi.Mode().IsRegular() {
			return hinted(fmt.Errorf("kill path %s is not a regular file", killPath),
				fmt.Sprintf("remove the linked or non-regular %s entry manually, then retry init", killPath))
		}
	} else if !os.IsNotExist(kerr) {
		return kerr
	}
	if err := os.MkdirAll(p.world, 0o755); err != nil {
		return err
	}
	for _, d := range [][]string{
		{"inbox"}, {"notes"}, {"journal"}, {"quarantine"}, {"social", "inbox"}, {"social", "outbox"},
	} {
		if _, err := confinedCreateDir(p.world, d...); err != nil {
			return err
		}
	}
	var id string
	const softIdentity = "curious"
	var seededNotes []string
	cleanupSeeds := func() error {
		var errs []error
		for _, note := range seededNotes {
			if rerr := os.Remove(note); rerr != nil && !os.IsNotExist(rerr) {
				errs = append(errs, fmt.Errorf("remove seed %s: %w", note, rerr))
			}
		}
		if len(seededNotes) > 0 {
			if serr := syncDirPath(filepath.Join(p.world, "notes")); serr != nil {
				errs = append(errs, fmt.Errorf("sync notes dir: %w", serr))
			}
		}
		seededNotes = nil
		return errors.Join(errs...)
	}
	joinRollback := func(primary, rollbackErr error) error {
		if rollbackErr == nil {
			return primary
		}
		if primary == nil {
			return rollbackErr
		}
		return fmt.Errorf("%w (rollback incomplete: %v)", primary, rollbackErr)
	}
	if *force {
		id, err = newID()
		if err != nil {
			return err
		}
		seededNotes, err = seedWorldNotesTracked(p.world, id, softIdentity, cfg.SeedNotes)
		if err != nil {
			return err
		}
	}
	type movedPath struct{ from, to string }
	var moved []movedPath
	var movedWorldDirs []string
	layoutCreated := false
	archived := ""
	// removeFreshAdapterLayout removes adapter state dirs recreated by this
	// failed init before an archived directory is restored over them (Windows
	// cannot rename onto an existing non-empty directory).
	removeFreshAdapterLayout := func() error {
		var errs []error
		for _, dir := range movedWorldDirs {
			li, lerr := os.Lstat(dir)
			if lerr != nil {
				if os.IsNotExist(lerr) {
					continue
				}
				errs = append(errs, fmt.Errorf("stat fresh adapter dir %s: %w", dir, lerr))
				continue
			}
			if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
				errs = append(errs, fmt.Errorf("fresh adapter dir %s is not a plain directory", dir))
				continue
			}
			rel, rerr := filepath.Rel(p.world, dir)
			if rerr != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
				errs = append(errs, fmt.Errorf("fresh adapter dir %s escapes world", dir))
				continue
			}
			if rerr := os.RemoveAll(dir); rerr != nil {
				errs = append(errs, fmt.Errorf("remove fresh adapter dir %s: %w", dir, rerr))
			}
		}
		return errors.Join(errs...)
	}
	rollbackMoves := func() error {
		var errs []error
		if layoutCreated && len(movedWorldDirs) > 0 {
			if rerr := removeFreshAdapterLayout(); rerr != nil {
				errs = append(errs, rerr)
			}
		}
		for i := len(moved) - 1; i >= 0; i-- {
			if rerr := os.Rename(moved[i].to, moved[i].from); rerr != nil {
				errs = append(errs, fmt.Errorf("restore %s: %w", moved[i].from, rerr))
			}
		}
		if serr := cleanupSeeds(); serr != nil {
			errs = append(errs, serr)
		}
		return errors.Join(errs...)
	}
	var s *store.Store
	rollbackInit := func(removeConfig bool) error {
		var errs []error
		if s != nil {
			if cerr := s.Close(); cerr != nil {
				errs = append(errs, fmt.Errorf("close new active log: %w", cerr))
			}
			s = nil
		}
		if rerr := os.Remove(eventsPath(p.dir)); rerr != nil && !os.IsNotExist(rerr) {
			errs = append(errs, fmt.Errorf("remove new events log: %w", rerr))
		}
		if removeConfig {
			if rerr := os.Remove(organismConfigPath(p.dir)); rerr != nil && !os.IsNotExist(rerr) {
				errs = append(errs, fmt.Errorf("remove new organism config: %w", rerr))
			}
		}
		if layoutCreated && len(movedWorldDirs) > 0 {
			if rerr := removeFreshAdapterLayout(); rerr != nil {
				errs = append(errs, rerr)
			}
		}
		for i := len(moved) - 1; i >= 0; i-- {
			if rerr := os.Rename(moved[i].to, moved[i].from); rerr != nil {
				errs = append(errs, fmt.Errorf("restore %s: %w", moved[i].from, rerr))
			}
		}
		if serr := cleanupSeeds(); serr != nil {
			errs = append(errs, serr)
		}
		return errors.Join(errs...)
	}
	if *force {
		ts := time.Now().UnixNano()
		// The active log, snapshot, archived segments, reserve leases and config
		// belong to the old organism; move them aside so the fresh organism cannot
		// fold retired history, inherit stale leases or read the old config.
		// Adapter-owned world state (e.g. workspace tasks/requests/results) is
		// archived the same way unless -keep-world is given, so a fresh organism
		// cannot fold or re-notice old adapter world data. Roll back earlier
		// renames if a later archive step fails.
		targets := []string{eventsPath(p.dir), store.SnapshotPath(p.dir), store.ArchiveDir(p.dir), effect.LeaseDir(p.dir), organismConfigPath(p.dir)}
		if !*keepWorld {
			for _, parts := range worldpkg.AllStateDirs() {
				validParts := len(parts) > 0
				for _, part := range parts {
					if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
						validParts = false
					}
				}
				if !validParts {
					return joinRollback(fmt.Errorf("invalid adapter state dir parts %v", parts), rollbackMoves())
				}
				dir := filepath.Join(append([]string{p.world}, parts...)...)
				li, lerr := os.Lstat(dir)
				if lerr != nil {
					if os.IsNotExist(lerr) {
						continue
					}
					return joinRollback(lerr, rollbackMoves())
				}
				if li.Mode()&os.ModeSymlink != 0 || !li.IsDir() {
					return joinRollback(fmt.Errorf("adapter state path %s is not a plain directory", dir), rollbackMoves())
				}
				targets = append(targets, dir)
				movedWorldDirs = append(movedWorldDirs, dir)
			}
		}
		for i, target := range targets {
			if _, serr := os.Stat(target); serr == nil {
				dest := fmt.Sprintf("%s.sealed-%d", target, ts)
				if err := os.Rename(target, dest); err != nil {
					return joinRollback(fmt.Errorf("archive %s: %w", target, err), rollbackMoves())
				}
				moved = append(moved, movedPath{from: target, to: dest})
				if i == 0 {
					archived = dest
				}
			} else if !os.IsNotExist(serr) {
				return joinRollback(serr, rollbackMoves())
			}
		}
	}
	if cfg.WorldAdapter != "" {
		layoutCreated = true
		// Track adapter state roots this init is about to create so a failed
		// layout is cleaned up even when no prior adapter state dir existed to
		// archive; pre-existing dirs (e.g. -keep-world) are left untouched.
		var terr error
		movedWorldDirs, terr = adapterLayoutCleanupDirs(cfg, p.world, movedWorldDirs)
		if terr != nil {
			return joinRollback(terr, rollbackInit(false))
		}
		if err := worldpkg.EnsureLayoutFor(cfg, p.world); err != nil {
			return joinRollback(fmt.Errorf("create world adapter layout: %w", err), rollbackInit(false))
		}
	}
	var evs []core.Event
	s, evs, err = store.Open(eventsPath(p.dir))
	if err != nil {
		return joinRollback(err, rollbackInit(false))
	}
	defer func() {
		if s != nil {
			_ = s.Close()
		}
	}()
	if len(evs) > 0 {
		// A torn tail cut during Open must be visible like any other boot. This
		// path owns a pre-existing initialized log, so it is not rolled back as a
		// failed fresh init.
		if s.TruncatedBytes() > 0 {
			ev := core.LogTruncated{BytesRemoved: s.TruncatedBytes(), ResumedAtSeq: s.LastSeq() + 1}
			if err := s.AppendGroup([]core.Event{ev}, nil, true); err != nil {
				return err
			}
		}
		fmt.Println("already initialized")
		return nil
	}
	// Seed notes before config/Genesis so a seed failure cannot leave an
	// initialized organism with an incomplete world. Config is still written
	// before Genesis so a crash cannot leave an LLM-enabled Genesis without it.
	if id == "" {
		id, err = newID()
		if err != nil {
			return joinRollback(err, rollbackInit(false))
		}
		seededNotes, err = seedWorldNotesTracked(p.world, id, softIdentity, cfg.SeedNotes)
		if err != nil {
			return joinRollback(err, rollbackInit(false))
		}
	}
	// A residual kill-switch file would seal the freshly initialized organism
	// on its first run; clear it while the init lock is held.
	if kerr := os.Remove(killPath); kerr != nil && !os.IsNotExist(kerr) {
		return joinRollback(hinted(fmt.Errorf("clear stale kill file: %w", kerr),
			fmt.Sprintf("remove %s manually, then retry init", killPath)), rollbackInit(false))
	}
	if err := writeOrganismConfig(p.dir, cfg); err != nil {
		return joinRollback(err, rollbackInit(true))
	}
	if err := s.AppendGroup([]core.Event{core.Genesis{OrganismID: id, SoftIdentity: softIdentity, ConfigHash: cfgHash}}, nil, true); err != nil {
		return joinRollback(err, rollbackInit(true))
	}
	// A torn first record can be cut before any valid Genesis exists; record the
	// sanctioned cut right after the fresh Genesis so it is part of the history.
	if removed := s.TruncatedBytes(); removed > 0 {
		ev := core.LogTruncated{BytesRemoved: removed, ResumedAtSeq: s.LastSeq() + 1}
		if err := s.AppendGroup([]core.Event{ev}, nil, true); err != nil {
			return joinRollback(err, rollbackInit(true))
		}
	}
	if archived != "" {
		fmt.Printf("archived previous log to %s\n", archived)
	}
	fmt.Printf("initialized organism %s\n", id)
	return nil
}

// readModel loads the folded state for READ-ONLY commands. It never writes and
// never takes the lock: status/self/narrative must not mutate the log (an earlier
// version reconciled orphan effects here, so a "status" call could append records
// without holding the lock). Boot state comes from the snapshot + active tail;
// the full verified record history is returned for view commands.
func readModel(p *paths) (config.Config, core.State, []store.Sequenced, error) {
	cfg, err := loadOrganismConfig(p.dir)
	if err != nil {
		return cfg, core.State{}, nil, err
	}
	loaded, err := store.LoadRead(p.dir)
	if err != nil {
		return cfg, core.State{}, nil, err
	}
	var st core.State
	if loaded.Snapshot != nil {
		if err := checkSnapshotConfigHash(cfg, loaded.Snapshot); err != nil {
			return cfg, core.State{}, nil, err
		}
		st, _, _ = core.Reduce(cfg, loaded.Snapshot.State, loaded.Events)
	} else {
		if len(loaded.Events) == 0 {
			return cfg, core.State{}, nil, fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir)
		}
		if err := checkConfigHash(cfg, loaded.Events); err != nil {
			return cfg, core.State{}, nil, err
		}
		st, _, _ = core.Reduce(cfg, core.NewState(), loaded.Events)
	}
	recs, err := store.ReadAllSequenced(p.dir)
	if err != nil {
		return cfg, core.State{}, nil, err
	}
	if len(recs) == 0 {
		return cfg, core.State{}, nil, fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir)
	}
	return cfg, st, recs, nil
}

func checkSnapshotConfigHash(cfg config.Config, snap *store.Snapshot) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	want, err := cfg.Hash()
	if err != nil {
		return err
	}
	if snap.ConfigHash != want {
		return fmt.Errorf("config hash mismatch: snapshot %s != running config %s (config is immutable per organism)", snap.ConfigHash, want)
	}
	return nil
}

// checkConfigForState verifies the immutable config against the snapshot when
// one exists (pruned archives may no longer carry the Genesis record), else
// against the genesis-rooted event list.
func checkConfigForState(p *paths, cfg config.Config, evs []core.Event) error {
	snap, err := store.LoadSnapshot(p.dir)
	if err != nil {
		if errors.Is(err, store.ErrSnapshotCorrupt) {
			// A corrupt snapshot can be recovered by full replay when the log is
			// genesis-rooted; verify the immutable config against that history.
			return checkConfigHash(cfg, evs)
		}
		return err
	}
	if snap != nil {
		return checkSnapshotConfigHash(cfg, snap)
	}
	return checkConfigHash(cfg, evs)
}

// checkConfigHash verifies the log's Genesis config hash matches the running
// config: config is immutable per organism (P8). Older logs without a hash pass.
func checkConfigHash(cfg config.Config, evs []core.Event) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	want, err := cfg.Hash()
	if err != nil {
		return err
	}
	if len(evs) == 0 {
		return fmt.Errorf("empty log: missing Genesis record")
	}
	first, ok := evs[0].(core.Genesis)
	if !ok {
		return fmt.Errorf("log does not begin with a Genesis record (first event is %s)", evs[0].Kind())
	}
	if first.ConfigHash != "" && first.ConfigHash != want {
		return fmt.Errorf("config hash mismatch: log genesis %s != running config %s (config is immutable per organism)", first.ConfigHash, want)
	}
	return nil
}

func lastSeq(recs []store.Sequenced) uint64 {
	if len(recs) == 0 {
		return 0
	}
	return recs[len(recs)-1].Seq
}

// loadWrite opens the store for writing, replays, and reconciles orphan effects.
// The caller MUST hold the state-dir lock first (reconcile appends records).
func loadWrite(p *paths) (config.Config, core.State, *store.Store, bootrec.Result, error) {
	cfg, err := loadOrganismConfig(p.dir)
	if err != nil {
		return cfg, core.State{}, nil, bootrec.Result{}, err
	}
	loaded, s, err := store.LoadWrite(p.dir)
	if err != nil {
		return cfg, core.State{}, nil, bootrec.Result{}, err
	}
	fail := func(werr error) (config.Config, core.State, *store.Store, bootrec.Result, error) {
		s.Close()
		return cfg, core.State{}, nil, bootrec.Result{}, werr
	}
	if loaded.Snapshot == nil && len(loaded.Events) == 0 {
		return fail(fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir))
	}
	var st core.State
	if loaded.Snapshot != nil {
		st, _, _ = core.Reduce(cfg, loaded.Snapshot.State, loaded.Events)
	} else {
		st, _, _ = core.Reduce(cfg, core.NewState(), loaded.Events)
	}
	sess := session.New(cfg, st)
	// State at the active segment's base, captured before a torn-tail cut record
	// is appended: a refreshed snapshot aligns with that base so the active log
	// can keep carrying the LogTruncated record after it.
	baseSt := sess.St
	// A torn/corrupt tail was cut off by the loader: log the one sanctioned cut
	// (LogTruncated) BEFORE any later check can fail (e.g. a config-hash mismatch)
	// so the cut itself is part of the valid history.
	if removed := s.TruncatedBytes(); removed > 0 {
		ev := core.LogTruncated{BytesRemoved: removed, ResumedAtSeq: s.LastSeq() + 1}
		nextSt, em, _ := sess.Preview([]core.Event{ev})
		if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
			return fail(err)
		}
		sess.Commit(nextSt)
	}
	if loaded.Snapshot != nil {
		if err := checkSnapshotConfigHash(cfg, loaded.Snapshot); err != nil {
			return fail(err)
		}
	} else if err := checkConfigHash(cfg, loaded.Events); err != nil {
		return fail(err)
	}
	// A crash between the archive rename and the snapshot write leaves an old
	// snapshot behind recovered archive tail records and no active history yet.
	// Refresh the snapshot to the recovered active base now that it aligns, so
	// future boots stay fast (and a corrupt snapshot is repaired on write path).
	if loaded.ActiveRecords == 0 && len(loaded.Events) > 0 &&
		(loaded.Snapshot == nil || loaded.Snapshot.Seq != s.BaseSeq()) {
		cfgHash, herr := cfg.Hash()
		if herr != nil {
			return fail(herr)
		}
		snap := store.Snapshot{
			Version:    store.SnapshotVersion,
			Seq:        s.BaseSeq(),
			Hash:       s.BaseHash(),
			ConfigHash: cfgHash,
			State:      baseSt,
		}
		if base, ok, aerr := store.OldestArchiveBase(p.dir); aerr != nil {
			return fail(aerr)
		} else if ok {
			snap.ArchiveBaseSeq = base.Seq
			snap.ArchiveBaseHash = base.Hash
		}
		if err := store.WriteSnapshot(p.dir, snap); err != nil {
			return fail(err)
		}
	}

	// Reconcile effects planned but never confirmed (crash between effect and
	// append), by checking the artifact against its planned hash. Rotation only
	// happens at settled tick boundaries, so the tail carries any unresolved plan.
	// The configured world adapter's request dir is a closed allowed artifact
	// dir in addition to journal/social outbox.
	extraDirs := worldpkg.ArtifactDirsFor(cfg)
	adapter, aerr := worldpkg.ForConfig(cfg, p.world)
	if aerr != nil {
		return fail(aerr)
	}
	bootRes, err := bootrec.Reconcile(sess, s, loaded.Events, func(path, hash string) (bool, bool) {
		if rec, ok := adapter.(worldpkg.ArtifactReconciler); ok {
			if matched, denied, handled := rec.ArtifactCheck(path, hash); handled {
				return matched, denied
			}
		}
		return effect.ArtifactCheckWith(p.world, path, hash, extraDirs)
	})
	if err != nil {
		return fail(err)
	}
	if cleaned := effect.SweepStaleTempsFor(p.world, extraDirs); cleaned > 0 {
		fmt.Fprintf(os.Stderr, "boot: removed %d stale effect temp file(s)\n", cleaned)
	}
	return cfg, sess.St, s, bootRes, nil
}

func doStatus(args []string) error {
	fs := newFlagSet("status")
	p := addPathFlags(fs)
	if err := parseArgs(fs, args); err != nil {
		return err
	}

	cfg, st, recs, err := readModel(p)
	if err != nil {
		return err
	}
	h := health.Assess(cfg, recs, st, time.Now().UnixMilli())

	// The one human signal first, then the detail.
	fmt.Printf("liveness = %s  reason=%q  last_action_age_s=%.0f  next_expected=%s\n",
		h.Verdict, h.Reason, h.LastActionAgeS, health.HumanDuration(h.NextExpectedS))
	if st.Habitat != nil {
		if habitat.Valid(*st.Habitat) {
			fmt.Printf("habitat = place=%s carrying=%d grove_yield=%d hunger=%.2f\n",
				st.Habitat.Place, st.Habitat.Carrying, st.Habitat.GroveYield, st.Habitat.Hunger)
		} else {
			fmt.Println("habitat = invalid")
		}
	}
	invalidHabitat := st.Habitat != nil && !habitat.Valid(*st.Habitat)
	invalidWorld := st.World != nil && !core.ValidWorld(st.World)
	if st.World != nil || cfg.WorldAdapter != "" {
		if invalidWorld {
			fmt.Println("world = invalid")
		} else {
			ws := st.World
			if ws == nil {
				ws = &core.WorldState{}
			}
			code := ws.LastResultCode
			if code == "" {
				code = "none"
			}
			adapterName := cfg.WorldAdapter
			if adapterName == "" {
				adapterName = "unknown"
			}
			fmt.Printf("world = adapter=%s pending=%d queued=%d submitted=%d results=%d ok=%d failed=%d last_code=%s\n",
				adapterName, len(ws.Pending), len(ws.Queued), ws.Submitted, ws.Results, ws.OK, ws.Failed, code)
		}
	}
	invalidPlan := st.Plan != nil && !core.ValidPlan(st.Plan)
	if st.Plan != nil {
		if invalidPlan {
			fmt.Println("plan = invalid")
		} else {
			goal := st.Plan.GoalID
			if goal == "" {
				goal = "none"
			}
			fmt.Printf("plan = id=%s goal=%s next=%d/%d steps=%s\n",
				st.Plan.ID, goal, st.Plan.Next, len(st.Plan.Steps), strings.Join(st.Plan.Steps, ","))
		}
	}

	stateView, _ := statusStateForJSON(st)
	payload := map[string]any{
		"verdict":            h.Verdict,
		"meaningful_actions": h.Meaningful,
		"seq":                lastSeq(recs),
		"state":              stateView,
	}
	if invalidHabitat {
		payload["habitat_invalid"] = true
	}
	if invalidWorld {
		payload["world_invalid"] = true
	}
	if invalidPlan {
		payload["plan_invalid"] = true
	}
	if st.World != nil || cfg.WorldAdapter != "" {
		adapterName := cfg.WorldAdapter
		if adapterName == "" {
			adapterName = "unknown"
		}
		payload["world_adapter"] = adapterName
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func statusStateForJSON(st core.State) (core.State, bool) {
	invalid := false
	view := st
	if st.Habitat != nil && !habitat.Valid(*st.Habitat) {
		view.Habitat = nil
		invalid = true
	}
	if st.World != nil && !core.ValidWorld(st.World) {
		view.World = nil
		invalid = true
	}
	if st.Plan != nil && !core.ValidPlan(st.Plan) {
		view.Plan = nil
		invalid = true
	}
	return view, invalid
}

func doTail(args []string) error {
	fs := newFlagSet("tail")
	p := addPathFlags(fs)
	n := fs.Int("n", 20, "number of records from the end")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *n < 0 {
		return usagef("-n must be >= 0, got %d", *n)
	}
	const maxTailN = 10000
	if *n > maxTailN {
		return usagef("-n must be <= %d (diagnostics are bounded), got %d", maxTailN, *n)
	}

	recs, err := store.ReadAllSequenced(p.dir)
	if err != nil {
		return err
	}
	if len(recs) == 0 {
		return fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir)
	}
	start := 0
	if len(recs) > *n {
		start = len(recs) - *n
	}
	for _, r := range recs[start:] {
		_, payload, err := core.Encode(r.Event)
		if err != nil {
			return err
		}
		fmt.Printf("%d\t%s\t%s\n", r.Seq, r.Kind, string(payload))
	}
	return nil
}

func doSimulate(args []string) error {
	fs := newFlagSet("simulate")
	p := addPathFlags(fs)
	n := fs.Int("n", 200, "number of ticks")
	dtMs := fs.Int64("dt", 500, "tick dt in ms")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *n < 0 || *dtMs <= 0 {
		return usagef("-n must be >= 0 and -dt must be > 0 (got n=%d dt=%d)", *n, *dtMs)
	}
	// Reject duration overflow: a wrapped step/span would write decreasing or
	// future tick timestamps (false "clock jumped" in status).
	stepCheck := time.Duration(*dtMs) * time.Millisecond
	if stepCheck <= 0 || *dtMs > 24*60*60*1000 {
		return usagef("-dt out of range: %d ms", *dtMs)
	}
	if *n > 1 && stepCheck*time.Duration(*n-1) <= 0 {
		return usagef("-n * -dt overflows the simulated span (n=%d dt=%d)", *n, *dtMs)
	}
	cfgPre, cerr := loadOrganismConfig(p.dir)
	if cerr != nil {
		return cerr
	}
	if cfgPre.LLMEnabled {
		return hinted(fmt.Errorf("simulate refuses LLM-enabled organism configs"),
			"run simulate only on an LLM-disabled organism or use a fresh state dir; simulation must stay offline")
	}
	if err := requireInitialized(p); err != nil {
		return err
	}

	// Write path: take the lock BEFORE loading/reconciling.
	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	cfg, st, s, bootRes, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return deadSealError(p)
	}
	if bootRes.Recovered > 0 {
		fmt.Fprintf(os.Stderr, "boot reconciliation recovered %d planned effect(s)\n", bootRes.Recovered)
	}
	if st.Mode == core.ModeHalt {
		if bootRes.Orphaned > 0 || bootRes.Unknown > 0 {
			return bootOrphanError(bootRes)
		}
		return fmt.Errorf("organism is halted; run `buddy resume` before simulating")
	}

	// Drive the REAL runner with a fake clock so effects actually run (journals are
	// written, curiosity is satisfied) but no wall-clock waiting is needed. Backdate
	// the fake clock by the simulated span so the LAST synthetic tick lands at ~real
	// now: starting at now would stamp every tick in the future and make `status`
	// report a false "clock jumped" after a simulation.
	step := time.Duration(*dtMs) * time.Millisecond
	start := time.Now()
	if *n > 0 {
		start = start.Add(-step * time.Duration(*n-1))
	}
	fake := clock.NewFake(start)
	sess := session.New(cfg, st)
	r := run.New(cfg, sess, s, p.world, fake)
	r.SetInterval(step) // synthetic cadence: avoid false stall diagnostics
	for i := 0; i < *n; i++ {
		if err := r.Tick(fake.Now()); err != nil {
			return err
		}
		fake.Advance(step)
	}
	// Settle any in-flight async effect (e.g. an http world-request) before
	// syncing so simulate never exits with a stranded lease or an undelivered
	// completion record.
	if err := r.SettleAsync(fake.Now()); err != nil {
		return err
	}
	if err := s.Sync(); err != nil {
		return err
	}
	summary := map[string]any{
		"ticks":     *n,
		"lived_s":   sess.St.LivedSeconds,
		"mode":      sess.St.Mode,
		"energy":    sess.St.Energy.Deficit,
		"curiosity": sess.St.Curiosity.Deficit,
		"journals":  len(sess.St.JournalRefs),
		"sleeps":    sess.St.SleepCount,
		"seq":       s.LastSeq(),
	}
	if sess.St.Habitat != nil {
		if habitat.Valid(*sess.St.Habitat) {
			hab := sess.St.Habitat
			summary["habitat"] = map[string]any{
				"place":       hab.Place.String(),
				"hunger":      hab.Hunger,
				"carrying":    hab.Carrying,
				"grove_yield": hab.GroveYield,
				"moves":       hab.Moves,
				"forages":     hab.Forages,
				"eats":        hab.Eats,
			}
		} else {
			summary["habitat"] = map[string]any{"invalid": true}
		}
	}
	if sess.St.World != nil || cfg.WorldAdapter != "" {
		if sess.St.World != nil && !core.ValidWorld(sess.St.World) {
			summary["world"] = map[string]any{"invalid": true}
		} else {
			ws := sess.St.World
			if ws == nil {
				ws = &core.WorldState{}
			}
			summary["world"] = map[string]any{
				"adapter":   cfg.WorldAdapter,
				"pending":   len(ws.Pending),
				"queued":    len(ws.Queued),
				"submitted": ws.Submitted,
				"results":   ws.Results,
				"ok":        ws.OK,
				"failed":    ws.Failed,
				"last_code": ws.LastResultCode,
			}
		}
	}
	if sess.St.Plan != nil {
		if core.ValidPlan(sess.St.Plan) {
			p := sess.St.Plan
			summary["plan"] = map[string]any{
				"id":      p.ID,
				"goal_id": p.GoalID,
				"next":    p.Next,
				"steps":   append([]string(nil), p.Steps...),
			}
		} else {
			summary["plan"] = map[string]any{"invalid": true}
		}
	}
	b, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
}

func newID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "buddy-" + hex.EncodeToString(b[:]), nil
}

// isExpectedCanceledSettle reports whether a SettleAsync error is the expected
// terminal outcome of canceling an in-flight async effect during an already
// halted run (the EffectDone was logged and the lease released). The shutdown
// path ignores only this error so the terminal ResumeNote and the original halt
// hint are preserved.
func isExpectedCanceledSettle(err error, mode core.Mode) bool {
	return err != nil && mode == core.ModeHalt && strings.Contains(err.Error(), "effect canceled")
}

func doRun(args []string) error {
	fs := newFlagSet("run")
	p := addPathFlags(fs)
	interval := fs.Duration("interval", 500*time.Millisecond, "tick interval")
	maxTicks := fs.Int("ticks", 0, "stop after N ticks (0 = until interrupted)")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *maxTicks < 0 {
		return usagef("-ticks must be >= 0, got %d", *maxTicks)
	}
	if err := requireInitialized(p); err != nil {
		return err
	}
	cfgPre, preErr := loadOrganismConfig(p.dir)
	if preErr != nil {
		return preErr
	}
	thinker, preErr := newThinker(cfgPre)
	if preErr != nil {
		return preErr
	}

	// Write path: take the lock BEFORE loading/reconciling.
	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	cfg, st, s, bootRes, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return deadSealError(p)
	}
	if bootRes.Recovered > 0 {
		fmt.Fprintf(os.Stderr, "boot reconciliation recovered %d planned effect(s)\n", bootRes.Recovered)
	}
	if st.Mode == core.ModeHalt {
		if bootRes.Orphaned > 0 || bootRes.Unknown > 0 {
			return bootOrphanError(bootRes)
		}
		return fmt.Errorf("organism is halted; run `buddy resume` before running")
	}

	if cfg.LLMEnabled && thinker == nil {
		thinker, preErr = newThinker(cfg)
		if preErr != nil {
			return preErr
		}
	}

	tickEvery := effectiveInterval(cfg, *interval)
	sess := session.New(cfg, st)
	r := run.New(cfg, sess, s, p.world, clock.Real())
	r.SetInterval(tickEvery)
	if thinker != nil {
		r.SetThinker(thinker)
	}
	// Any in-flight async effect must settle before this command releases the
	// state lock (the shutdown path also settles before writing its terminal group).
	defer func() { _ = r.SettleAsync(time.Now()) }()

	// Boot briefing: the first event after replay, so cold start is deterministic.
	brief := core.Briefing{OrganismID: st.OrganismID}
	nextSt, bem, _ := sess.Preview([]core.Event{brief})
	if err := s.AppendGroup([]core.Event{brief}, bem, true); err != nil {
		return err
	}
	sess.Commit(nextSt)
	fmt.Fprintf(os.Stderr, "Buddy %s awake. mode=%d energy_deficit=%.2f curiosity_deficit=%.2f\n",
		st.OrganismID, sess.St.Mode, sess.St.Energy.Deficit, sess.St.Curiosity.Deficit)
	fmt.Fprintln(os.Stderr, selfmodel.Render(selfmodel.Describe(cfg, sess.St, s.LastSeq()), cfg))

	stop := make(chan os.Signal, 1)
	stopNotify := notifyShutdownSignals(stop)
	defer stopNotify()
	// Kill-switch poll: state/kill triggers the same graceful sealed shutdown as
	// a signal. The poller is context-cancelled and waited for before the state
	// lock is released (defer LIFO: this cleanup runs before lock.Release).
	watchCtx, cancelWatch := context.WithCancel(context.Background())
	var watchWG sync.WaitGroup
	killCh := make(chan struct{}, 1)
	killPath := filepath.Join(p.dir, "kill")
	watchWG.Add(1)
	go func() {
		defer watchWG.Done()
		pollEvery := tickEvery
		if pollEvery <= 0 || pollEvery > 500*time.Millisecond {
			pollEvery = 500 * time.Millisecond
		}
		safety.PollKillFile(watchCtx, killPath, pollEvery, killCh)
	}()
	defer func() {
		cancelWatch()
		watchWG.Wait()
	}()
	// Timer-based grid (not time.Ticker): a Ticker silently drops ticks when the
	// loop falls behind; here a missed grid slot is logged as a visible BudgetTrip
	// and the grid resyncs, so no backlog and no drift.
	timer := time.NewTimer(tickEvery)
	defer timer.Stop()
	next := time.Now().Add(tickEvery)
	n := 0
	shutdown := func(seal bool, reason core.HaltReason) error {
		// Finish any in-flight async effect and fold its completion before the
		// terminal group so no effect/lease outlives the loop. A Canceled effect
		// during an already-halted mode is an expected terminal completion (the
		// EffectDone is logged and the lease released); do not let it swallow the
		// terminal ResumeNote or replace the original hinted halt error.
		if serr := r.SettleAsync(time.Now()); serr != nil {
			if !isExpectedCanceledSettle(serr, sess.St.Mode) {
				return serr
			}
		}
		// One fsynced terminal group: a crash between two writes must not leave a
		// ResumeNote without its Dead marker (or vice versa).
		note := core.ResumeNote{Ts: time.Now().UnixMilli(), LastMode: sess.St.Mode, TickCount: sess.St.TickCount}
		evs := []core.Event{note}
		if seal {
			// Dead is the sealed end-of-life marker, written on intentional shutdown
			// (signal / kill file). A debug -ticks stop only writes the resume note,
			// so repeated runs against the same state dir still work.
			evs = append(evs, core.Dead{Ts: time.Now().UnixMilli(), Reason: reason})
		}
		nextSt, em, _ := sess.Preview(evs)
		if err := s.AppendGroup(evs, em, true); err != nil {
			return err
		}
		sess.Commit(nextSt)
		fmt.Fprintln(os.Stderr, "shutting down")
		return nil
	}
	for {
		select {
		case <-stop:
			return shutdown(true, core.HaltSignal)
		case <-killCh:
			return shutdown(true, core.HaltKillSwitch)
		case <-timer.C:
			now := time.Now()
			late := now.Sub(next)
			cadence := r.Cadence(tickEvery)
			if late > cadence {
				// The loop fell more than a whole cadence behind: a grid slot was
				// dropped. Make it visible (BudgetTrip) and resync instead of piling up.
				if err := r.NoteScheduleLag(late, cadence, now); err != nil {
					if strings.HasPrefix(err.Error(), "halted:") {
						// Rung-4 halt via scheduler lag is a clean terminal exit too.
						if serr := shutdown(false, 0); serr != nil {
							return serr
						}
						return hinted(err, "clear the cause, then run `buddy resume` and retry.")
					}
					return err
				}
			}
			if err := r.Tick(now); err != nil {
				if strings.HasPrefix(err.Error(), "halted:") {
					// A halt is a clean terminal exit: log the ResumeNote and tell the
					// operator the real recovery (clear the cause, then resume).
					if serr := shutdown(false, 0); serr != nil {
						return serr
					}
					return hinted(err, "clear the cause (e.g. remove the oversized inbox file or fix I/O), then run `buddy resume` and retry.")
				}
				return err
			}
			n++
			if *maxTicks > 0 && n >= *maxTicks {
				return shutdown(false, 0)
			}
			// Pace the next slot against the POST-tick cadence: a coalescing trip
			// slows it and a recovery step shrinks it again. This also resyncs after
			// a schedule-lag trip without carrying a backlog.
			next = now.Add(r.Cadence(tickEvery))
			d := time.Until(next)
			if d < 0 {
				d = 0
			}
			timer.Reset(d)
		}
	}
}

func doCorpseCheck(args []string) error {
	fs := newFlagSet("corpse-check")
	ticks := fs.Int("ticks", 20000, "ticks per arm (synthetic mode)")
	novel := fs.Int("novel-every", 900, "inject a novel item every N ticks")
	useLog := fs.Bool("log", false, "evaluate a REAL run from -dir's event log instead of synthetic arms")
	p := addPathFlags(fs)
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	// Real-log mode: measure aliveness on an actual lived trace.
	if *useLog {
		cfg, cerr := loadOrganismConfig(p.dir)
		if cerr != nil {
			return cerr
		}
		recs, err := store.ReadAllSequenced(p.dir)
		if err != nil {
			return err
		}
		if len(recs) == 0 {
			return fmt.Errorf("no real run in %s: no log records; run `buddy run -dir %s` first", p.dir, p.dir)
		}
		evs := make([]core.Event, 0, len(recs))
		for _, r := range recs {
			evs = append(evs, r.Event)
		}
		if err := checkConfigForState(p, cfg, evs); err != nil {
			return err
		}
		v, durS := corpsecheck.EvaluateLog(recs)
		status := "ALIVE"
		if !v.Pass {
			status = "ZOMBIE"
		}
		fmt.Printf("real run  %-7s actions=%d entropy=%.2f distinct=%d max=%.2f per_h=%.1f ac=%.2f peak=%.2f run=%d gap=%.0fs latency=%.1fs over %.0fs %v\n",
			status, v.ActionCount, v.Entropy, v.DistinctActions, v.MaxActionShare, v.JournalPerHour,
			v.Autocorr1, v.SpectralPeak, v.LongestRun, v.MaxAwakeGapS, v.NoticeLatencyS, durS, v.Reasons)
		if !v.Pass {
			return fmt.Errorf("corpse-check failed: real run trace is not alive (%v)", v.Reasons)
		}
		return nil
	}
	// Synthetic mode only: -ticks/-novel-every apply here and uses the LLM-disabled
	// default config.
	if *ticks < 1 || *novel < 0 {
		return usagef("-ticks must be >= 1 and -novel-every >= 0 (got ticks=%d novel=%d)", *ticks, *novel)
	}
	cfg := config.Default()

	hours := float64(*ticks) * 0.5 / 3600.0
	arms := []struct {
		name string
		arm  corpsecheck.Arm
		nov  int
	}{
		{"live", corpsecheck.ArmLive, *novel},
		{"dead", corpsecheck.ArmDead, 0},
		{"metronome", corpsecheck.ArmMetronome, 0},
	}
	ok := true
	for _, a := range arms {
		v := corpsecheck.Evaluate(corpsecheck.Simulate(cfg, a.arm, *ticks, a.nov), hours)
		status := "ALIVE"
		if !v.Pass {
			status = "ZOMBIE"
		}
		if a.name == "live" {
			if !v.Pass {
				ok = false
			}
		} else if v.Pass {
			ok = false // dead/metronome must fail
		}
		fmt.Printf("%-10s %-7s entropy=%.2f distinct=%d max=%.2f per_h=%.1f %v\n",
			a.name, status, v.Entropy, v.DistinctActions, v.MaxActionShare, v.JournalPerHour, v.Reasons)
	}
	if !ok {
		return fmt.Errorf("corpse-check failed: live must pass and dead/metronome must fail")
	}

	// Drive causality: perturb each live drive's rate ±10%; a decorative drive
	// (action mix unchanged) fails the gate.
	// Ablate at the same novel cadence as the synthetic arms so the causality check
	// probes the same stimulus regime.
	ab := corpsecheck.Ablate(cfg, *ticks, *novel, "corpse-check")
	for name, a := range ab {
		state := "CAUSAL"
		if a.Decorative() {
			state = "DECORATIVE"
			ok = false
		}
		fmt.Printf("ablate %-10s %-10s mixDelta=%.3f (up=%.3f down=%.3f)\n", name, state, a.MixDelta, a.Up, a.Down)
	}
	if !ok {
		return fmt.Errorf("corpse-check failed: a live drive is decorative")
	}
	fmt.Println("corpse-check: OK (live alive; dead & metronome rejected; drives causal)")
	return nil
}

func validateGoalText(s string) (string, error) {
	if cleaned, ok := core.CleanGoalText(s); ok {
		return cleaned, nil
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", fmt.Errorf("goal text must not be empty")
	}
	if len([]rune(trimmed)) > core.GoalTextMaxRunes {
		return "", fmt.Errorf("goal text too long (max %d runes)", core.GoalTextMaxRunes)
	}
	return "", fmt.Errorf("goal text must not contain control characters")
}

func validGoalID(id string) bool { return core.ValidOperatorID(id) }

func newGoalID() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "g-" + hex.EncodeToString(b[:]), nil
}

func cliOneLine(s string, max int) string {
	s = strings.ToValidUTF8(s, "")
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r == 0x2028 || r == 0x2029 {
			r = ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
			continue
		}
		if n >= max {
			b.WriteString("...")
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

// doGoal lists, adds (upserts), or retires persistent operator goals. Goal
// writes go through the same append-then-commit log path under the state lock.
func doGoal(args []string) error {
	fs := newFlagSet("goal")
	p := addPathFlags(fs)
	add := fs.String("add", "", "add or replace a goal with this text")
	retire := fs.String("retire", "", "retire a goal by id")
	id := fs.String("id", "", "goal id for -add (default: generated)")
	mutability := fs.String("mutability", core.GoalMutabilityFixed, "goal mutability: fixed|adjustable")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *add == "" && *retire == "" {
		_, st, _, err := readModel(p)
		if err != nil {
			return err
		}
		if len(st.Goals) == 0 {
			fmt.Println("no goals")
			return nil
		}
		for _, g := range st.Goals {
			fmt.Printf("%s\t%s\t%s\t%s\n", g.ID, g.Mutability, g.Provenance, cliOneLine(g.Text, 200))
		}
		return nil
	}
	if *add != "" && *retire != "" {
		return usagef("-add and -retire are mutually exclusive")
	}
	if *add != "" {
		text, err := validateGoalText(*add)
		if err != nil {
			return usagef("%v", err)
		}
		if *mutability != core.GoalMutabilityFixed && *mutability != core.GoalMutabilityAdjustable {
			return usagef("-mutability must be %q or %q, got %q", core.GoalMutabilityFixed, core.GoalMutabilityAdjustable, *mutability)
		}
		if *id == "" {
			gen, gerr := newGoalID()
			if gerr != nil {
				return gerr
			}
			*id = gen
		}
		if !validGoalID(*id) {
			return usagef("invalid goal id %q", *id)
		}
		if err := requireInitialized(p); err != nil {
			return err
		}
		lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
		if err != nil {
			return err
		}
		defer lock.Release()
		cfg, st, s, bootRes, err := loadWrite(p)
		if err != nil {
			return err
		}
		defer s.Close()
		if st.Dead {
			return deadSealError(p)
		}
		if st.Mode == core.ModeHalt {
			if bootRes.Orphaned > 0 || bootRes.Unknown > 0 {
				return bootOrphanError(bootRes)
			}
			return fmt.Errorf("organism is halted; run `buddy resume` before changing goals")
		}
		sess := session.New(cfg, st)
		ev := core.GoalSet{ID: *id, Text: text, Provenance: core.ProvenanceOperator, Mutability: *mutability, Ts: time.Now().UnixMilli()}
		nextSt, em, _ := sess.Preview([]core.Event{ev})
		if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
			return err
		}
		sess.Commit(nextSt)
		fmt.Printf("goal set %s\n", *id)
		return nil
	}
	// -retire
	if !validGoalID(*retire) {
		return usagef("invalid goal id %q", *retire)
	}
	if err := requireInitialized(p); err != nil {
		return err
	}
	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()
	cfg, st, s, bootRes, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return deadSealError(p)
	}
	if st.Mode == core.ModeHalt {
		if bootRes.Orphaned > 0 || bootRes.Unknown > 0 {
			return bootOrphanError(bootRes)
		}
		return fmt.Errorf("organism is halted; run `buddy resume` before retiring goals")
	}
	found := false
	for _, g := range st.Goals {
		if g.ID == *retire {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("no such goal %q; run `buddy goal -dir %s` to list", *retire, p.dir)
	}
	sess := session.New(cfg, st)
	ev := core.GoalRetired{ID: *retire, Provenance: core.ProvenanceOperator}
	nextSt, em, _ := sess.Preview([]core.Event{ev})
	if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
		return err
	}
	sess.Commit(nextSt)
	fmt.Printf("goal retired %s\n", *retire)
	return nil
}

func validateSocialText(s string) ([]byte, error) {
	if !utf8.ValidString(s) {
		return nil, fmt.Errorf("message text must be valid UTF-8")
	}
	if strings.TrimSpace(s) == "" {
		return nil, fmt.Errorf("message text must not be empty")
	}
	if len([]rune(s)) > 2000 {
		return nil, fmt.Errorf("message text too long (max 2000 runes)")
	}
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return nil, fmt.Errorf("message text must not contain control characters")
		}
	}
	return []byte(s), nil
}

// doSocial lists folded peers or queues an incoming peer message into
// world/social/inbox via the same untrusted file channel (filename
// "<peer>__<hash>.txt"). Message content is never logged verbatim: perception
// hashes it and carries only a memory-only preview, so P9 holds for social too.
func doSocial(args []string) error {
	fs := newFlagSet("social")
	p := addPathFlags(fs)
	from := fs.String("from", "operator", "sender peer id for -text")
	text := fs.String("text", "", "queue an incoming peer message into world/social/inbox")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *text == "" {
		_, st, _, err := readModel(p)
		if err != nil {
			return err
		}
		if len(st.Peers) == 0 && st.SocialReceived == 0 && st.SocialSent == 0 {
			fmt.Println("no peers")
			return nil
		}
		fmt.Printf("social received=%d sent=%d last_peer=%s last_hash=%s\n",
			st.SocialReceived, st.SocialSent, st.LastPeer, cliOneLine(st.LastPeerHash, 64))
		for _, peer := range st.Peers {
			fmt.Printf("%s\treceived=%d\tsent=%d\tlast_seq=%d\n", peer.ID, peer.Received, peer.Sent, peer.LastSeq)
		}
		return nil
	}
	if !core.ValidPeerID(*from) {
		return usagef("invalid peer id %q (lowercase letters/digits/_-; 1..32 chars, starting alphanumeric)", *from)
	}
	body, err := validateSocialText(*text)
	if err != nil {
		return usagef("%v", err)
	}
	if err := requireInitialized(p); err != nil {
		return err
	}
	_, st, _, err := readModel(p)
	if err != nil {
		return err
	}
	if st.Dead {
		return deadSealError(p)
	}
	if st.Mode == core.ModeHalt {
		return fmt.Errorf("organism is halted; run `buddy resume` before queueing messages")
	}
	dir, derr := confinedCreateDir(p.world, "social", "inbox")
	if derr != nil {
		return derr
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	name := fmt.Sprintf("%s__%s.txt", *from, hash[:12])
	full := filepath.Join(dir, name)
	same, rerr := readConfinedInbox(dir, name, body)
	if rerr == nil {
		if same {
			fmt.Printf("message already queued %s\n", full)
			return nil
		}
		return fmt.Errorf("message file %s already exists with different content", full)
	}
	if !errors.Is(rerr, os.ErrNotExist) {
		if errors.Is(rerr, errUnsafeEntry) {
			return fmt.Errorf("message target %s is not a plain file", full)
		}
		return rerr
	}
	tmp, err := os.CreateTemp(dir, ".msg-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(body); err == nil {
		err = tmp.Sync()
	}
	cerr := tmp.Close()
	if err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := nooverwrite.Move(tmpName, full); err != nil {
		_ = os.Remove(tmpName)
		if errors.Is(err, os.ErrExist) {
			same, rerr := readConfinedInbox(dir, name, body)
			if rerr != nil {
				if errors.Is(rerr, errUnsafeEntry) {
					return fmt.Errorf("message target %s is not a plain file", full)
				}
				return rerr
			}
			if same {
				fmt.Printf("message already queued %s\n", full)
				return nil
			}
			return fmt.Errorf("message file %s already exists with different content", full)
		}
		return err
	}
	fmt.Printf("message queued %s (from %s, hash %s)\n", full, *from, hash)
	return nil
}

func readConfinedInbox(dir, name string, body []byte) (bool, error) {
	full, info, err := confinedFile(dir, name)
	if err != nil {
		return false, err
	}
	f, err := os.Open(full)
	if err != nil {
		return false, err
	}
	defer f.Close()
	post, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !post.Mode().IsRegular() || !os.SameFile(info, post) || hasExtraLink(full) {
		return false, fmt.Errorf("%w: %s changed during read", errUnsafeEntry, name)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(body))+1))
	if err != nil {
		return false, err
	}
	return bytes.Equal(data, body), nil
}

func validateMemoryText(s string) (string, error) {
	if cleaned, ok := core.CleanMemoryText(s); ok {
		return cleaned, nil
	}
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return "", fmt.Errorf("memory text must not be empty")
	}
	if len([]rune(trimmed)) > core.MemoryTextMaxRunes {
		return "", fmt.Errorf("memory text too long (max %d runes)", core.MemoryTextMaxRunes)
	}
	return "", fmt.Errorf("memory text must not contain control characters")
}

func newMemoryID() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return "m-" + hex.EncodeToString(b[:]), nil
}

// doMemory lists, remembers (upserts), or forgets persistent operator memories.
// Forgetting removes the active entry from folded state; the log retains the
// full history as the archive. Writes use the same append-then-commit path under
// the state lock as goals.
func doMemory(args []string) error {
	fs := newFlagSet("memory")
	p := addPathFlags(fs)
	add := fs.String("add", "", "remember or replace a memory with this text")
	forget := fs.String("forget", "", "forget a memory by id")
	id := fs.String("id", "", "memory id for -add (default: generated)")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *add == "" && *forget == "" {
		_, st, _, err := readModel(p)
		if err != nil {
			return err
		}
		if len(st.Memories) == 0 {
			fmt.Println("no memories")
			return nil
		}
		for _, m := range st.Memories {
			fmt.Printf("%s\t%s\t%s\n", m.ID, m.Provenance, cliOneLine(m.Text, 500))
		}
		return nil
	}
	if *add != "" && *forget != "" {
		return usagef("-add and -forget are mutually exclusive")
	}
	if *add != "" {
		text, err := validateMemoryText(*add)
		if err != nil {
			return usagef("%v", err)
		}
		if *id == "" {
			gen, gerr := newMemoryID()
			if gerr != nil {
				return gerr
			}
			*id = gen
		}
		if !validGoalID(*id) {
			return usagef("invalid memory id %q", *id)
		}
		if err := requireInitialized(p); err != nil {
			return err
		}
		lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
		if err != nil {
			return err
		}
		defer lock.Release()
		cfg, st, s, bootRes, err := loadWrite(p)
		if err != nil {
			return err
		}
		defer s.Close()
		if st.Dead {
			return deadSealError(p)
		}
		if st.Mode == core.ModeHalt {
			if bootRes.Orphaned > 0 || bootRes.Unknown > 0 {
				return bootOrphanError(bootRes)
			}
			return fmt.Errorf("organism is halted; run `buddy resume` before changing memories")
		}
		sess := session.New(cfg, st)
		ev := core.Remembered{ID: *id, Text: text, Provenance: core.ProvenanceOperator, Ts: time.Now().UnixMilli()}
		nextSt, em, _ := sess.Preview([]core.Event{ev})
		if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
			return err
		}
		sess.Commit(nextSt)
		fmt.Printf("memory remembered %s\n", *id)
		return nil
	}
	if !validGoalID(*forget) {
		return usagef("invalid memory id %q", *forget)
	}
	if err := requireInitialized(p); err != nil {
		return err
	}
	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()
	cfg, st, s, bootRes, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return deadSealError(p)
	}
	if st.Mode == core.ModeHalt {
		if bootRes.Orphaned > 0 || bootRes.Unknown > 0 {
			return bootOrphanError(bootRes)
		}
		return fmt.Errorf("organism is halted; run `buddy resume` before forgetting memories")
	}
	found := false
	for _, m := range st.Memories {
		if m.ID == *forget {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("no such memory %q; run `buddy memory -dir %s` to list", *forget, p.dir)
	}
	sess := session.New(cfg, st)
	ev := core.Forgotten{ID: *forget, Provenance: core.ProvenanceOperator}
	nextSt, em, _ := sess.Preview([]core.Event{ev})
	if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
		return err
	}
	sess.Commit(nextSt)
	fmt.Printf("memory forgotten %s\n", *forget)
	return nil
}

const maxRecallDocBytes = 64 * 1024

func readWorldDocs(world, subdir, source string) ([]retrieval.Doc, error) {
	dir, derr := confinedDir(world, subdir)
	if derr != nil {
		if errors.Is(derr, os.ErrNotExist) {
			return nil, nil
		}
		return nil, derr
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var docs []retrieval.Doc
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		full, info, cerr := confinedFile(dir, e.Name())
		if cerr != nil {
			if errors.Is(cerr, errUnsafeEntry) {
				continue // linked/hardlinked/non-regular entry: never read it
			}
			return nil, fmt.Errorf("recall %s: %w", e.Name(), cerr)
		}
		f, oerr := os.Open(full)
		if oerr != nil {
			return nil, fmt.Errorf("recall open %s: %w", e.Name(), oerr)
		}
		post, serr := f.Stat()
		if serr != nil {
			_ = f.Close()
			return nil, fmt.Errorf("recall stat %s: %w", e.Name(), serr)
		}
		if !post.Mode().IsRegular() || !os.SameFile(info, post) || hasExtraLink(full) {
			_ = f.Close()
			continue
		}
		data, rerr := io.ReadAll(io.LimitReader(f, maxRecallDocBytes))
		cerrClose := f.Close()
		if rerr != nil {
			return nil, fmt.Errorf("recall read %s: %w", e.Name(), rerr)
		}
		if cerrClose != nil {
			return nil, fmt.Errorf("recall close %s: %w", e.Name(), cerrClose)
		}
		docs = append(docs, retrieval.Doc{
			ID: e.Name(), Source: source, Text: string(data), TsMs: info.ModTime().UnixMilli(),
		})
	}
	return docs, nil
}

// collectDocs gathers recallable memories: journal entries, notes, and the
// folded persistent goals (when state is initialized).
func collectDocs(p *paths) ([]retrieval.Doc, error) {
	docs, err := readWorldDocs(p.world, "journal", "journal")
	if err != nil {
		return nil, err
	}
	notes, err := readWorldDocs(p.world, "notes", "notes")
	if err != nil {
		return nil, err
	}
	docs = append(docs, notes...)
	if _, st, _, rerr := readModel(p); rerr != nil {
		// A state dir with an initialized log must load cleanly; dropping
		// goals/memories here would silently corrupt recall rankings.
		if store.HasLog(p.dir) {
			return nil, rerr
		}
	} else {
		for _, g := range st.Goals {
			docs = append(docs, retrieval.Doc{ID: g.ID, Source: "goal", Text: g.Text, TsMs: g.Ts})
		}
		for _, m := range st.Memories {
			docs = append(docs, retrieval.Doc{ID: m.ID, Source: "memory", Text: m.Text, TsMs: m.Ts})
		}
	}
	return docs, nil
}

// doRecall ranks world memories (journal, notes, goals) by recency, substring
// and deterministic vector similarity.
func doRecall(args []string) error {
	fs := newFlagSet("recall")
	p := addPathFlags(fs)
	q := fs.String("q", "", "query text (empty ranks by recency)")
	n := fs.Int("n", 5, "maximum results")
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if *n < 1 {
		return usagef("-n must be >= 1, got %d", *n)
	}
	docs, err := collectDocs(p)
	if err != nil {
		return err
	}
	if len(docs) == 0 {
		return fmt.Errorf("no memories found under %s (state=%s); write journal entries/notes first", p.world, p.dir)
	}
	hits := retrieval.Rank(docs, *q, time.Now().UnixMilli(), *n)
	for _, h := range hits {
		fmt.Printf("%.3f\t%s\t%s\tsub=%.0f\tvec=%.2f\t%s\n",
			h.Score, h.Doc.Source, h.Doc.ID, h.Substring, h.Similarity, cliOneLine(h.Doc.Text, 120))
	}
	return nil
}

func doSelf(args []string) error {
	fs := newFlagSet("self")
	p := addPathFlags(fs)
	if err := parseArgs(fs, args); err != nil {
		return err
	}

	cfg, st, recs, err := readModel(p)
	if err != nil {
		return err
	}
	f := selfmodel.Describe(cfg, st, lastSeq(recs))
	fmt.Print(selfmodel.Render(f, cfg))
	return nil
}

func doNarrative(args []string) error {
	fs := newFlagSet("narrative")
	p := addPathFlags(fs)
	if err := parseArgs(fs, args); err != nil {
		return err
	}

	cfg, st, recs, err := readModel(p)
	if err != nil {
		return err
	}
	n := narrative.Build(cfg, recs, st)
	if u := n.Uncited(); len(u) != 0 {
		return fmt.Errorf("internal: %d uncited narrative claims", len(u))
	}
	fmt.Print(narrative.Render(n))
	return nil
}

// doResume is the operator-side exit from Halt: it appends a Resume event (under
// the state-dir lock) so a halted organism can run again. A sealed (Dead) organism
// cannot be resumed.
func doResume(args []string) error {
	fs := newFlagSet("resume")
	p := addPathFlags(fs)
	if err := parseArgs(fs, args); err != nil {
		return err
	}
	if err := requireInitialized(p); err != nil {
		return err
	}

	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	cfg, st, s, bootRes, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return deadSealError(p)
	}
	if bootRes.Recovered > 0 {
		fmt.Fprintf(os.Stderr, "boot reconciliation recovered %d planned effect(s)\n", bootRes.Recovered)
	}
	if bootRes.Orphaned > 0 || bootRes.Unknown > 0 {
		// Boot reconciliation just created this halt in the same command; do not
		// clear it silently. A second `buddy resume` (after investigating) clears
		// the persisted halt normally.
		return bootOrphanError(bootRes)
	}
	if st.Mode != core.ModeHalt {
		fmt.Println("not halted; nothing to resume")
		return nil
	}
	sess := session.New(cfg, st)
	ev := core.Resume{Cause: core.CauseOperator}
	nextSt, em, _ := sess.Preview([]core.Event{ev})
	if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
		return err
	}
	sess.Commit(nextSt)
	fmt.Println("resumed")
	return nil
}
