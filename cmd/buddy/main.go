package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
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

func main() {
	if len(os.Args) < 2 {
		usage()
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
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Print(`buddy <command> [flags]

  init       create state dir, genesis, world dirs
  run        the living tick (Ctrl-C or -ticks N to stop)
  resume     operator exit from Halt (clears a halted organism so run works again)
  status     liveness verdict + folded state (one human signal first)
  tail       last N log records (seq + kind + payload)
  self       deterministic self-record + forward forecast
  narrative  citation-backed self-story
  simulate   run N synthetic ticks (real runner, fake clock)
  corpse-check  liveness gate (live/dead/metronome + drive ablation); -log for a real run

flags: -dir <state dir> (default "state"), -world <world dir> (default "world")
`)
}

func eventsPath(dir string) string { return filepath.Join(dir, "events.log") }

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
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	p := addPathFlags(fs)
	_ = fs.Parse(args)

	if err := os.MkdirAll(p.dir, 0o755); err != nil {
		return err
	}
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
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)
	return cfg, st, recs, nil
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
	st, _, _ := core.Reduce(cfg, core.NewState(), evs)

	sess := session.New(cfg, st)
	// A torn/corrupt tail was cut off by store.Open: log the one sanctioned cut
	// (LogTruncated) so the cut itself is part of the valid history.
	if removed := s.TruncatedBytes(); removed > 0 {
		ev := core.LogTruncated{BytesRemoved: removed, ResumedAtSeq: s.LastSeq()}
		_, em, _ := sess.Advance([]core.Event{ev})
		if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
			s.Close()
			return cfg, core.State{}, nil, err
		}
	}

	// Reconcile effects planned but never confirmed (crash between effect and
	// append), by checking the artifact against its planned hash.
	if _, _, err := bootrec.Reconcile(sess, s, evs, effect.ArtifactMatches); err != nil {
		s.Close()
		return cfg, core.State{}, nil, err
	}
	return cfg, sess.St, s, nil
}

func doStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	p := addPathFlags(fs)
	_ = fs.Parse(args)

	cfg, st, recs, err := readModel(p)
	if err != nil {
		return err
	}
	h := health.Assess(cfg, recs, st, time.Now().UnixMilli())

	// The one human signal first, then the detail.
	fmt.Printf("liveness = %s  reason=%q  last_action_age_s=%.0f  next_expected_s=%s\n",
		h.Verdict, h.Reason, h.LastActionAgeS, health.HumanDuration(h.NextExpectedS))

	b, _ := json.MarshalIndent(map[string]any{
		"verdict":            h.Verdict,
		"meaningful_actions": h.Meaningful,
		"seq":                lastSeq(recs),
		"state":              st,
	}, "", "  ")
	fmt.Println(string(b))
	return nil
}

func doTail(args []string) error {
	fs := flag.NewFlagSet("tail", flag.ExitOnError)
	p := addPathFlags(fs)
	n := fs.Int("n", 20, "number of records from the end")
	_ = fs.Parse(args)

	recs, err := store.ReadSequenced(eventsPath(p.dir))
	if err != nil {
		return err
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
	fs := flag.NewFlagSet("simulate", flag.ExitOnError)
	p := addPathFlags(fs)
	n := fs.Int("n", 200, "number of ticks")
	dtMs := fs.Int64("dt", 500, "tick dt in ms")
	_ = fs.Parse(args)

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

	// Drive the REAL runner with a fake clock so effects actually run (journals are
	// written, curiosity is satisfied) but no wall-clock waiting is needed. The
	// fake clock starts at the real now so log timestamps stay coherent for status.
	fake := clock.NewFake(time.Now())
	sess := session.New(cfg, st)
	r := run.New(cfg, sess, s, p.world, fake)
	step := time.Duration(*dtMs) * time.Millisecond
	for i := 0; i < *n; i++ {
		if err := r.Tick(fake.Now()); err != nil {
			return err
		}
		fake.Advance(step)
	}
	if err := s.Sync(); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(map[string]any{
		"ticks":     *n,
		"lived_s":   sess.St.LivedSeconds,
		"mode":      sess.St.Mode,
		"energy":    sess.St.Energy.Deficit,
		"curiosity": sess.St.Curiosity.Deficit,
		"journals":  len(sess.St.JournalRefs),
		"sleeps":    sess.St.SleepCount,
		"seq":       s.LastSeq(),
	}, "", "  ")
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
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	p := addPathFlags(fs)
	interval := fs.Duration("interval", 500*time.Millisecond, "tick interval")
	maxTicks := fs.Int("ticks", 0, "stop after N ticks (0 = until interrupted)")
	_ = fs.Parse(args)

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

	sess := session.New(cfg, st)
	r := run.New(cfg, sess, s, p.world, clock.Real())
	r.SetInterval(*interval)

	// Boot briefing: the first event after replay, so cold start is deterministic.
	brief := core.Briefing{OrganismID: st.OrganismID}
	_, bem, _ := sess.Advance([]core.Event{brief})
	if err := s.AppendGroup([]core.Event{brief}, bem, true); err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Buddy %s awake. mode=%d energy=%.2f curiosity=%.2f\n",
		st.OrganismID, sess.St.Mode, sess.St.Energy.Deficit, sess.St.Curiosity.Deficit)
	fmt.Fprintln(os.Stderr, selfmodel.Render(selfmodel.Describe(cfg, sess.St, s.LastSeq()), cfg))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	n := 0
	shutdown := func(seal bool) error {
		note := core.ResumeNote{Ts: time.Now().UnixMilli(), LastMode: sess.St.Mode, TickCount: sess.St.TickCount}
		_, em, _ := sess.Advance([]core.Event{note})
		if err := s.AppendGroup([]core.Event{note}, em, true); err != nil {
			return err
		}
		if seal {
			// Dead is the sealed end-of-life marker, written on intentional shutdown
			// (signal). A debug -ticks stop only writes the resume note, so repeated
			// runs against the same state dir still work.
			dead := core.Dead{Ts: time.Now().UnixMilli()}
			_, em2, _ := sess.Advance([]core.Event{dead})
			if err := s.AppendGroup([]core.Event{dead}, em2, true); err != nil {
				return err
			}
		}
		fmt.Fprintln(os.Stderr, "shutting down")
		return nil
	}
	for {
		select {
		case <-stop:
			return shutdown(true)
		case t := <-ticker.C:
			if err := r.Tick(t); err != nil {
				return err
			}
			n++
			if *maxTicks > 0 && n >= *maxTicks {
				return shutdown(false)
			}
		}
	}
}

func doCorpseCheck(args []string) error {
	fs := flag.NewFlagSet("corpse-check", flag.ExitOnError)
	ticks := fs.Int("ticks", 20000, "ticks per arm (synthetic mode)")
	novel := fs.Int("novel-every", 900, "inject a novel item every N ticks")
	useLog := fs.Bool("log", false, "evaluate a REAL run from -dir's event log instead of synthetic arms")
	p := addPathFlags(fs)
	_ = fs.Parse(args)

	cfg := config.Default()

	// Real-log mode: measure aliveness on an actual lived trace.
	if *useLog {
		recs, err := store.ReadSequenced(eventsPath(p.dir))
		if err != nil {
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
		return nil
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
	ab := corpsecheck.Ablate(cfg, *ticks, 60, "corpse-check")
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
	fs := flag.NewFlagSet("self", flag.ExitOnError)
	p := addPathFlags(fs)
	_ = fs.Parse(args)

	cfg, st, recs, err := readModel(p)
	if err != nil {
		return err
	}
	f := selfmodel.Describe(cfg, st, lastSeq(recs))
	fmt.Print(selfmodel.Render(f, cfg))
	return nil
}

func doNarrative(args []string) error {
	fs := flag.NewFlagSet("narrative", flag.ExitOnError)
	p := addPathFlags(fs)
	_ = fs.Parse(args)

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
	fs := flag.NewFlagSet("resume", flag.ExitOnError)
	p := addPathFlags(fs)
	_ = fs.Parse(args)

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
	_, em, _ := sess.Advance([]core.Event{ev})
	if err := s.AppendGroup([]core.Event{ev}, em, true); err != nil {
		return err
	}
	fmt.Println("resumed")
	return nil
}
