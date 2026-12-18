package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"buddy/internal/bootrec"
	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/corpsecheck"
	"buddy/internal/health"
	"buddy/internal/narrative"
	"buddy/internal/run"
	"buddy/internal/selfmodel"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/store"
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

// newFlagSet builds a subcommand FlagSet whose -h/--help goes to stdout (like
// top-level --help) instead of the flag package's default stderr dump.
func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	fs.Usage = func() {
		// Help goes to stdout (like top-level --help); parse errors stay on stderr.
		prev := fs.Output()
		fs.SetOutput(os.Stdout)
		fmt.Fprintf(os.Stdout, "usage: buddy %s [flags]\n", name)
		fs.PrintDefaults()
		fs.SetOutput(prev)
	}
	return fs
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
	case "-h", "--help", "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "error: unknown command %q\nWhy: no such subcommand exists.\nFix: run `buddy --help` for the command list.\n\n", cmd)
		usageErr()
		os.Exit(2)
	}
	if err != nil {
		var ue usageError
		if errors.As(err, &ue) {
			fmt.Fprintf(os.Stderr, "error: %v\nWhy: invalid usage.\nFix: run `buddy %s -h` or `buddy --help` for the valid flags.\n\n", err, cmd)
			usageErr()
			os.Exit(2)
		}
		fix := "inspect the message above, check -dir/-world paths and the log, then retry."
		var he hintError
		if errors.As(err, &he) {
			fix = he.fix
		}
		fmt.Fprintf(os.Stderr, "error: %v\nWhy: the command could not complete as requested.\nFix: %s\n", err, fix)
		os.Exit(1)
	}
}

// parseArgs parses flags and rejects stray positional arguments (typos like
// `run ticks 100` would otherwise silently become an indefinite run).
func parseArgs(fs *flag.FlagSet, args []string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usagef("unexpected arguments %v (flags use -name value)", fs.Args())
	}
	return nil
}

// usageErr writes usage to stderr for error paths; usage() stays on stdout for --help.
func usageErr() { fmt.Fprint(os.Stderr, usageText) }

const usageText = `buddy <command> [flags]

  init       create state dir, genesis, world dirs
  run        the living tick (-ticks N stops resumable; Ctrl-C seals Dead permanently)
  resume     operator exit from Halt (clears Halt/degradation; cannot revive sealed Dead)
  status     liveness verdict + folded state (one human signal first)
  tail       last N log records (seq + kind + payload)
  self       deterministic self-record + forward forecast
  narrative  citation-backed self-story
  simulate   run N synthetic ticks (real runner, fake clock)
  corpse-check  liveness gate (live/dead/metronome + drive ablation); -log for a real run

flags: -dir <state dir> (default "state"), -world <world dir> (default "world")
`

func usage() { fmt.Print(usageText) }

func eventsPath(dir string) string { return filepath.Join(dir, "events.log") }

// requireInitialized rejects write commands on a missing state dir BEFORE the
// lock/store open would create the directory and an empty events.log.
func requireInitialized(p *paths) error {
	if _, err := os.Stat(eventsPath(p.dir)); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir)
		}
		return err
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

func doInit(args []string) error {
	fs := newFlagSet("init")
	p := addPathFlags(fs)
	if err := parseArgs(fs, args); err != nil {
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
	for _, d := range []string{"inbox", "notes", "journal", "quarantine"} {
		if err := os.MkdirAll(filepath.Join(p.world, d), 0o755); err != nil {
			return err
		}
	}
	cfg := config.Default()
	cfgHash, err := cfg.Hash()
	if err != nil {
		return err
	}
	s, evs, err := store.Open(eventsPath(p.dir))
	if err != nil {
		return err
	}
	defer s.Close()
	if len(evs) > 0 {
		// A torn tail cut during Open must be visible like any other boot.
		if s.TruncatedBytes() > 0 {
			ev := core.LogTruncated{BytesRemoved: s.TruncatedBytes(), ResumedAtSeq: s.LastSeq() + 1}
			if err := s.AppendGroup([]core.Event{ev}, nil, true); err != nil {
				return err
			}
		}
		fmt.Println("already initialized")
		return nil
	}
	id, err := newID()
	if err != nil {
		return err
	}
	if err := s.AppendGroup([]core.Event{core.Genesis{OrganismID: id, SoftIdentity: "curious", ConfigHash: cfgHash}}, nil, true); err != nil {
		return err
	}
	fmt.Printf("initialized organism %s\n", id)
	return nil
}

// readModel loads the folded state for READ-ONLY commands. It never writes and
// never takes the lock: status/self/narrative must not mutate the log (an earlier
// version reconciled orphan effects here, so a "status" call could append records
// without holding the lock).
func readModel(p *paths) (config.Config, core.State, []store.Sequenced, error) {
	cfg := config.Default()
	recs, err := store.ReadSequenced(eventsPath(p.dir))
	if err != nil {
		return cfg, core.State{}, nil, err
	}
	if len(recs) == 0 {
		return cfg, core.State{}, nil, fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir)
	}
	evs := make([]core.Event, 0, len(recs))
	for _, r := range recs {
		evs = append(evs, r.Event)
	}
	if err := checkConfigHash(cfg, evs); err != nil {
		return cfg, core.State{}, nil, err
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	return cfg, st, recs, nil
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
func loadWrite(p *paths) (config.Config, core.State, *store.Store, error) {
	cfg := config.Default()
	s, evs, err := store.Open(eventsPath(p.dir))
	if err != nil {
		return cfg, core.State{}, nil, err
	}
	if len(evs) == 0 {
		s.Close()
		return cfg, core.State{}, nil, fmt.Errorf("not initialized; run: buddy init -dir %s", p.dir)
	}
	if err := checkConfigHash(cfg, evs); err != nil {
		s.Close()
		return cfg, core.State{}, nil, err
	}
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)

	sess := session.New(cfg, st)
	// A torn/corrupt tail was cut off by store.Open: log the one sanctioned cut
	// (LogTruncated) so the cut itself is part of the valid history.
	if removed := s.TruncatedBytes(); removed > 0 {
		ev := core.LogTruncated{BytesRemoved: removed, ResumedAtSeq: s.LastSeq() + 1}
		nextSt, em, _ := sess.Preview([]core.Event{ev})
		if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
			s.Close()
			return cfg, core.State{}, nil, err
		}
		sess.Commit(nextSt)
	}

	// Reconcile effects planned but never confirmed (crash between effect and
	// append), by checking the artifact against its planned hash.
	if _, _, err := bootrec.Reconcile(sess, s, evs, func(path, hash string) (bool, bool) { return effect.ArtifactCheck(p.world, path, hash) }); err != nil {
		s.Close()
		return cfg, core.State{}, nil, err
	}
	return cfg, sess.St, s, nil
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

	b, err := json.MarshalIndent(map[string]any{
		"verdict":            h.Verdict,
		"meaningful_actions": h.Meaningful,
		"seq":                lastSeq(recs),
		"state":              st,
	}, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(b))
	return nil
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

	recs, err := store.ReadSequenced(eventsPath(p.dir))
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
	if err := requireInitialized(p); err != nil {
		return err
	}

	// Write path: take the lock BEFORE loading/reconciling.
	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	cfg, st, s, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return fmt.Errorf("this organism is sealed (Dead); init a fresh state dir to start a new one")
	}
	if st.Mode == core.ModeHalt {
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
	if err := s.Sync(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(map[string]any{
		"ticks":     *n,
		"lived_s":   sess.St.LivedSeconds,
		"mode":      sess.St.Mode,
		"energy":    sess.St.Energy.Deficit,
		"curiosity": sess.St.Curiosity.Deficit,
		"journals":  len(sess.St.JournalRefs),
		"sleeps":    sess.St.SleepCount,
		"seq":       s.LastSeq(),
	}, "", "  ")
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

	// Write path: take the lock BEFORE loading/reconciling.
	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	cfg, st, s, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return fmt.Errorf("this organism is sealed (Dead); init a fresh state dir to start a new one")
	}
	if st.Mode == core.ModeHalt {
		return fmt.Errorf("organism is halted; run `buddy resume` before running")
	}

	sess := session.New(cfg, st)
	r := run.New(cfg, sess, s, p.world, clock.Real())
	r.SetInterval(*interval)

	// Boot briefing: the first event after replay, so cold start is deterministic.
	brief := core.Briefing{OrganismID: st.OrganismID}
	nextSt, bem, _ := sess.Preview([]core.Event{brief})
	if err := s.AppendGroup([]core.Event{brief}, bem, true); err != nil {
		return err
	}
	sess.Commit(nextSt)
	fmt.Fprintf(os.Stderr, "Buddy %s awake. mode=%d energy=%.2f curiosity=%.2f\n",
		st.OrganismID, sess.St.Mode, sess.St.Energy.Deficit, sess.St.Curiosity.Deficit)
	fmt.Fprintln(os.Stderr, selfmodel.Render(selfmodel.Describe(cfg, sess.St, s.LastSeq()), cfg))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	tickEvery := *interval
	if tickEvery <= 0 {
		tickEvery = 500 * time.Millisecond
	}
	// Timer-based grid (not time.Ticker): a Ticker silently drops ticks when the
	// loop falls behind; here a missed grid slot is logged as a visible BudgetTrip
	// and the grid resyncs, so no backlog and no drift.
	timer := time.NewTimer(tickEvery)
	defer timer.Stop()
	next := time.Now().Add(tickEvery)
	n := 0
	shutdown := func(seal bool) error {
		// One fsynced terminal group: a crash between two writes must not leave a
		// ResumeNote without its Dead marker (or vice versa).
		note := core.ResumeNote{Ts: time.Now().UnixMilli(), LastMode: sess.St.Mode, TickCount: sess.St.TickCount}
		evs := []core.Event{note}
		if seal {
			// Dead is the sealed end-of-life marker, written on intentional shutdown
			// (signal). A debug -ticks stop only writes the resume note, so repeated
			// runs against the same state dir still work.
			evs = append(evs, core.Dead{Ts: time.Now().UnixMilli()})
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
			return shutdown(true)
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
						_ = shutdown(false)
						return hinted(err, "clear the cause, then run `buddy resume` and retry.")
					}
					return err
				}
			}
			if err := r.Tick(now); err != nil {
				if strings.HasPrefix(err.Error(), "halted:") {
					// A halt is a clean terminal exit: log the ResumeNote and tell the
					// operator the real recovery (clear the cause, then resume).
					_ = shutdown(false)
					return hinted(err, "clear the cause (e.g. remove the oversized inbox file or fix I/O), then run `buddy resume` and retry.")
				}
				return err
			}
			n++
			if *maxTicks > 0 && n >= *maxTicks {
				return shutdown(false)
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
	cfg := config.Default()

	// Real-log mode: measure aliveness on an actual lived trace.
	if *useLog {
		recs, err := store.ReadSequenced(eventsPath(p.dir))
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
		if err := checkConfigHash(cfg, evs); err != nil {
			return err
		}
		samples, durS := corpsecheck.FromLog(recs)
		hours := durS / 3600.0
		v := corpsecheck.Evaluate(samples, hours)
		status := "ALIVE"
		if !v.Pass {
			status = "ZOMBIE"
		}
		fmt.Printf("real run  %-7s actions=%d entropy=%.2f distinct=%d max=%.2f per_h=%.1f over %.0fs %v\n",
			status, v.ActionCount, v.Entropy, v.DistinctActions, v.MaxActionShare, v.JournalPerHour, durS, v.Reasons)
		if !v.Pass {
			return fmt.Errorf("corpse-check failed: real run trace is not alive (%v)", v.Reasons)
		}
		return nil
	}
	// Synthetic mode only: -ticks/-novel-every apply here.
	if *ticks < 1 || *novel < 0 {
		return usagef("-ticks must be >= 1 and -novel-every >= 0 (got ticks=%d novel=%d)", *ticks, *novel)
	}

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

	cfg, st, s, err := loadWrite(p)
	if err != nil {
		return err
	}
	defer s.Close()
	if st.Dead {
		return fmt.Errorf("this organism is sealed (Dead); cannot resume - init a fresh state dir")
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
