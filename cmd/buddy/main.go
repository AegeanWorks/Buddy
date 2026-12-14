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

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/run"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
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
	case "simulate":
		err = doSimulate(args)
	case "run":
		err = doRun(args)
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
  status     replay log and print current state
  simulate   run N synthetic ticks through the Session seam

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

func load(p *paths) (config.Config, core.State, *store.Store, error) {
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
	return cfg, st, s, nil
}

func doStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ExitOnError)
	p := addPathFlags(fs)
	_ = fs.Parse(args)

	_, st, s, err := load(p)
	if err != nil {
		return err
	}
	defer s.Close()
	b, _ := json.MarshalIndent(map[string]any{"seq": s.LastSeq(), "state": st}, "", "  ")
	fmt.Println(string(b))
	return nil
}

func doSimulate(args []string) error {
	fs := flag.NewFlagSet("simulate", flag.ExitOnError)
	p := addPathFlags(fs)
	n := fs.Int("n", 200, "number of ticks")
	dtMs := fs.Int64("dt", 500, "tick dt in ms")
	_ = fs.Parse(args)

	cfg, st, s, err := load(p)
	if err != nil {
		return err
	}
	defer s.Close()

	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	sess := session.New(cfg, st)
	dtNs := *dtMs * int64(1e6)
	for i := 0; i < *n; i++ {
		ts := int64(i) * *dtMs
		tick := []core.Event{core.Tick{Ts: ts, Dt: dtNs}}
		_, emitted, _ := sess.Advance(tick)
		if len(emitted) > 0 {
			sess.Advance(emitted)
		}
		if err := s.AppendGroup(tick, emitted, false); err != nil {
			return err
		}
	}
	if err := s.Sync(); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(map[string]any{
		"ticks":     *n,
		"mode":      sess.St.Mode,
		"energy":    sess.St.Energy.Deficit,
		"curiosity": sess.St.Curiosity.Deficit,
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

	cfg, st, s, err := load(p)
	if err != nil {
		return err
	}
	defer s.Close()

	lock, err := store.AcquireLock(filepath.Join(p.dir, "lock"))
	if err != nil {
		return err
	}
	defer lock.Release()

	sess := session.New(cfg, st)
	r := run.New(cfg, sess, s, p.world, clock.Real())

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()
	fmt.Fprintf(os.Stderr, "buddy running (interval %s); Ctrl-C to stop\n", *interval)
	n := 0
	for {
		select {
		case <-stop:
			fmt.Fprintln(os.Stderr, "shutting down")
			return nil
		case t := <-ticker.C:
			if err := r.Tick(t); err != nil {
				return err
			}
			n++
			if *maxTicks > 0 && n >= *maxTicks {
				return nil
			}
		}
	}
}
