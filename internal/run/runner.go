// Package run wires the pure core to the shell: perceive -> reduce -> govern ->
// effect, with the store logging every event before effects run. It is the only
// place that touches both sides, and it never mutates state outside Reduce.
package run

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"sync"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/effect"
	"buddy/internal/shell/perceive"
	"buddy/internal/shell/safety"
	"buddy/internal/shell/store"
	"buddy/internal/shell/think"
	worldpkg "buddy/internal/shell/worldadapter"
)

type asyncCompletion struct {
	req  core.EffectRequested
	plan core.EffectPlanned
	res  effect.Result
}

type thinkCompletion struct {
	req core.ThinkRequested
	res think.Result
}

const asyncLeaseTTL = 2 * time.Minute

type Runner struct {
	cfg         config.Config
	sess        *session.Session
	store       *store.Store
	perc        *perceive.Perceiver
	soc         *perceive.Perceiver
	world       worldpkg.Adapter
	eff         *effect.Effector
	gov         *safety.Governor
	clk         clock.Clock
	last        time.Time
	lastEnd     time.Time
	interval    time.Duration
	stalls      uint64
	asyncCh     chan asyncCompletion
	asyncWG     sync.WaitGroup
	asyncCancel context.CancelFunc
	runEffect   func(context.Context, core.EffectRequested, core.EffectPlanned, string) effect.Result

	thinker         think.Thinker
	thinkMu         sync.Mutex
	thinkDone       []thinkCompletion
	thinkWG         sync.WaitGroup
	thinkCancel     context.CancelFunc
	thinkInFlightID string

	// Degradation ladder (shell-level, logged via BudgetTrip/Degraded/Recovered).
	workBudget     time.Duration // 0 => use interval
	coldScanBudget time.Duration // Sense work above this logs a cold-scan BudgetTrip
	degradeLevel   int
	healthyTicks   int
	warnedLogCap   bool
}

func New(cfg config.Config, sess *session.Session, st *store.Store, world string, clk clock.Clock) *Runner {
	now := clk.Now()
	// The configured world adapter is constructed per runner (scanner state is
	// per process). Unknown adapters are already rejected by config.Validate;
	// a lookup error leaves the adapter disabled, so any forged world-request
	// effect is denied by the sink instead of silently served.
	adapter, _ := worldpkg.ForConfig(cfg, world)
	return &Runner{
		cfg:            cfg,
		sess:           sess,
		store:          st,
		perc:           perceive.New(world, cfg),
		soc:            perceive.NewSocial(world, cfg),
		world:          adapter,
		eff:            effect.NewWithAdapter(world, adapter),
		gov:            safety.New(cfg, now),
		clk:            clk,
		last:           now,
		interval:       500 * time.Millisecond,
		coldScanBudget: 100 * time.Millisecond,
		asyncCh:        make(chan asyncCompletion, 4),

		// Restore the ladder rung from folded state so shell behavior and the
		// reducer agree after a restart/resume (no split brain). Recovery timing
		// (healthyTicks) deliberately starts fresh: a restart needs a full
		// DegradeRecoverTicks healthy streak before stepping down.
		degradeLevel: int(sess.St.DegLevel),
	}
}

// SetInterval lets the caller declare the intended cadence so the stall detector
// can flag gaps that exceed it (a zombie that ticks-but-crawls is a defect).
func (r *Runner) SetInterval(d time.Duration) {
	if d > 0 {
		r.interval = d
	}
}

// SetThinker injects the optional advisory model seam. It is called only when
// the organism config enables LLM thinking; tests inject deterministic fakes.
func (r *Runner) SetThinker(t think.Thinker) {
	r.thinker = t
}

// Stalls reports how many Awake ticks waited longer than the stall threshold
// (2s floor, or 2x the cadence when larger), measured from the previous tick's end.
func (r *Runner) Stalls() uint64 { return r.stalls }

// SetWorkBudget overrides the per-tick work budget used by the degradation
// ladder. Zero (the default) means "use the tick interval". A negative budget
// trips on any tick (tests use it to simulate an over-budget environment).
func (r *Runner) SetWorkBudget(d time.Duration) {
	r.workBudget = d
}

// DegradeLevel reports the current degradation rung (0 = healthy).
func (r *Runner) DegradeLevel() int { return r.degradeLevel }

// Cadence returns the shell scheduling interval for the current ladder rung.
// Level >= 1 (coalesce ticks) doubles the interval so the shell does less work
// per unit time instead of falling further behind; higher rungs act inside Tick.
func (r *Runner) Cadence(base time.Duration) time.Duration {
	if base <= 0 {
		base = r.interval
	}
	if r.degradeLevel >= 1 {
		return 2 * base
	}
	return base
}

const maxDegradeLevel = 4

// Tick runs one iteration at time now. It returns a non-nil error only on a fatal
// append failure (the caller should shut down with a non-zero exit).
func (r *Runner) Tick(now time.Time) error {
	tickStart := r.clk.Now()
	defer func() {
		if r.sess.St.Dead || r.sess.St.Mode == core.ModeHalt {
			r.lastEnd = time.Time{}
			r.last = now
			return
		}
		processing := r.clk.Now().Sub(tickStart)
		if processing < 0 {
			processing = 0
		}
		r.lastEnd = now.Add(processing)
	}()
	// A halted or sealed organism must not tick: no appends, no self-tuning, no
	// sensing. It waits for an operator Resume (or a fresh state dir when sealed).
	if r.sess.St.Dead {
		r.cancelAsync()
		return fmt.Errorf("halted: organism is sealed (Dead); waiting for a fresh state dir")
	}
	// Keep the shell rung synced with folded state (e.g. an operator Resume in the
	// same process clears DegLevel in core; the shell must not stay at rung 4).
	r.degradeLevel = int(r.sess.St.DegLevel)
	if r.sess.St.Mode == core.ModeHalt {
		r.cancelAsync()
		return fmt.Errorf("halted: waiting for resume")
	}
	// Deliver any completed async effect before the rest of the tick so its
	// EffectDone (or failed+Halt) is folded as soon as it lands.
	if err := r.drainAsync(now); err != nil {
		return err
	}
	if err := r.drainThink(now); err != nil {
		return err
	}
	// Rotation first: archive the active segment and snapshot before the log cap
	// check so a full segment is compacted instead of halting the organism.
	if err := r.maybeRotate(); err != nil {
		return err
	}
	// Log-size cap: warn at 75%, halt at 100% (reached only when rotation is
	// disabled or deferred by an in-flight async effect; the cap still fails safe).
	if r.cfg.MaxLogBytes > 0 {
		if r.store.Bytes() >= r.cfg.MaxLogBytes {
			return r.halt(core.HaltBudget, "log size cap reached", now)
		}
		if !r.warnedLogCap && r.store.Bytes()*4 >= r.cfg.MaxLogBytes*3 {
			pct := 100 * r.store.Bytes() / r.cfg.MaxLogBytes
			warn(fmt.Sprintf("warning: log at %d%% of max_log_bytes (%d/%d bytes) at tick %d",
				pct, r.store.Bytes(), r.cfg.MaxLogBytes, r.sess.St.TickCount),
				"tick", r.sess.St.TickCount, "pct", pct)
			r.warnedLogCap = true
		}
	}
	start := r.clk.Now()
	if r.sess.St.Mode == core.ModeAwake && r.sess.St.TickCount > 0 && !r.lastEnd.IsZero() {
		gap := now.Sub(r.lastEnd)
		wallGap := time.Duration(now.UnixNano() - r.lastEnd.UnixNano())
		threshold := stallThreshold(r.Cadence(r.interval))
		// A wall/monotonic divergence is a system sleep or a wall-clock set, not
		// a stall: skip the stall diagnostic and let the baseline reset at end.
		if !clockDiverged(wallGap, gap) && gap > threshold {
			r.stalls++
			// Diagnostic stream only: a stall is a defect to surface, not a state
			// event (adding a non-state event to the log would break reducer-delta).
			warn(fmt.Sprintf("warning: stalled %s (>%s threshold) at tick %d",
				gap.Round(time.Millisecond), threshold, r.sess.St.TickCount),
				"tick", r.sess.St.TickCount, "gap", gap.String())
		}
	}
	// Under pressure (ladder level >= 2) perceive is RATE-LIMITED, never disabled:
	// the organism keeps sensing every Nth tick so it cannot become a zombie that
	// cannot see its world.
	var sensed []core.Event
	var coldTrip *core.BudgetTrip
	skipSense := r.degradeLevel >= 2 && r.degradeLevel < maxDegradeLevel &&
		r.sess.St.TickCount%uint64(r.degradeLevel) != 0
	if !skipSense {
		senseStart := time.Now()
		sensed = r.perc.Sense()
		// Social messages are sensed only when the primary inbox did not halt this
		// tick; a fail-closed inbox halt must not be diluted or followed by more
		// sensing. The social channel is optional (missing dir is quiet).
		if !containsHalt(sensed) {
			sensed = append(sensed, r.soc.Sense()...)
		}
		// The opt-in world adapter senses its own confined channels (workspace
		// inbox tasks and results). A fail-closed halt stops further sensing.
		if r.world != nil && !containsHalt(sensed) {
			sensed = append(sensed, r.world.Sense()...)
		}
		if trip, ok := coldScanTrip(time.Since(senseStart), r.coldScanBudget); ok {
			coldTrip = &trip
		}
	}
	evs := make([]core.Event, 0, len(sensed)+2)
	if coldTrip != nil {
		evs = append(evs, *coldTrip)
	}
	evs = append(evs, sensed...)
	dt := now.Sub(r.last)
	if dt < 0 {
		// Backward clock jump: clamp dt to 0 and rebase the shell clock to now so
		// later ticks measure real dt instead of staying frozen until wall time
		// catches up (any backward jump, not just > 1 minute).
		dt = 0
	}
	r.last = now
	evs = append(evs, core.Tick{Ts: now.UnixMilli(), Dt: int64(dt)})

	// Stage the fold first (no mutation), append durably, then commit: a failed
	// append never leaves live state ahead of the log.
	nextSt, emitted, reqs := r.sess.Preview(evs)
	thinkRequested := false
	habitatAction := false
	for _, ev := range emitted {
		switch ev.(type) {
		case core.ThinkRequested:
			thinkRequested = true
		case core.HabitatAction:
			habitatAction = true
		}
	}
	// fsync when this group carries an effect, a halt, a ThinkRequested (the
	// request must be durable before any HTTP call), or a habitat transition.
	fsync := len(reqs) > 0 || nextSt.Mode == core.ModeHalt || coldTrip != nil || thinkRequested || habitatAction
	if err := r.store.AppendGroup(evs, emitted, fsync); err != nil {
		return fmt.Errorf("append: %w", err)
	}
	r.sess.Commit(nextSt)
	if r.sess.St.Mode == core.ModeHalt {
		// A Halted event in this batch (e.g. a sensed input-caps halt) folded to
		// Halt this tick. Stop the loop like any halt, naming the actual reason.
		reason := ""
		for i := len(evs) - 1; i >= 0; i-- {
			if h, ok := evs[i].(core.Halted); ok {
				reason = reasonString(h.Reason)
				break
			}
		}
		if reason == "" {
			reason = "halted"
		}
		r.cancelAsync()
		return fmt.Errorf("halted: %s", reason)
	}
	if len(reqs) > 1 {
		return r.halt(core.HaltEffects, "too many effects in one tick", now)
	}
	for _, req := range reqs {
		if err := r.processRequest(req, now); err != nil {
			return err
		}
	}
	for _, ev := range emitted {
		switch e := ev.(type) {
		case core.ThinkRequested:
			if err := r.startThink(e, now); err != nil {
				return err
			}
		case core.ThinkTimedOut:
			if r.thinkInFlightID == e.ID {
				if r.thinkCancel != nil {
					r.thinkCancel()
					r.thinkCancel = nil
				}
				r.thinkInFlightID = ""
			}
		}
	}
	return r.observeBudget(r.clk.Now().Sub(start), now)
}

// processRequest governs, plans, and executes one requested effect: inline
// (trusted write-journal) or async (plan -> reserve lease -> EffectStarted ->
// background run; the completion is drained on a later Tick).
func (r *Runner) processRequest(req core.EffectRequested, now time.Time) error {
	if err := r.gov.Allow(req, now); err != nil {
		return r.halt(core.HaltVeto, err.Error(), now)
	}
	body, rerr := r.render(req, now)
	if rerr != nil {
		return r.halt(core.HaltVeto, "render: "+rerr.Error(), now)
	}
	plan, err := r.eff.Plan(req, body)
	if err != nil {
		reason := core.HaltAppend
		if effect.IsDenied(err) {
			reason = core.HaltVeto
		}
		return r.halt(reason, err.Error(), now)
	}
	// Log the plan BEFORE running (crash-safe recovery by hash).
	planSt, planEm, _ := r.sess.Preview([]core.Event{plan})
	if err := r.store.AppendGroup([]core.Event{plan}, planEm, true); err != nil {
		return fmt.Errorf("append plan: %w", err)
	}
	r.sess.Commit(planSt)
	if req.Delivery == core.DeliveryAsync {
		return r.startAsync(req, plan, body, now)
	}
	res := r.eff.Run(req, plan, body)
	done := core.EffectDone{ID: req.ID, OK: res.OK, Path: res.Path, Hash: res.Hash, Reason: res.Reason, Type: req.Type, To: req.To, TaskHash: req.TaskHash}
	if !res.OK {
		// P2: a denied/failed live effect halts, never continues silently. The
		// failure and the Halt are appended as ONE fsynced group so a crash
		// between them cannot leave a failed organism awake. Policy/confinement
		// denials are logged as HaltVeto; I/O failures as HaltAppend.
		reason := core.HaltAppend
		if res.Denied {
			reason = core.HaltVeto
		}
		halt := core.Halted{Reason: reason}
		nextSt, em2, _ := r.sess.Preview([]core.Event{done, halt})
		if err := r.store.AppendGroup([]core.Event{done, halt}, em2, true); err != nil {
			return fmt.Errorf("append failed effect + halt: %w", err)
		}
		r.sess.Commit(nextSt)
		return fmt.Errorf("halted: effect failed (%s)", res.Reason)
	}
	nextSt, em2, _ := r.sess.Preview([]core.Event{done})
	if err := r.store.AppendGroup([]core.Event{done}, em2, true); err != nil {
		return fmt.Errorf("append done (effect ran): %w", err)
	}
	r.sess.Commit(nextSt)
	return nil
}

// startAsync reserves the lease, logs EffectStarted, then runs the effect in a
// goroutine whose result is delivered to Tick via drainAsync. A slow effect
// therefore cannot wedge the tick loop.
func (r *Runner) startAsync(req core.EffectRequested, plan core.EffectPlanned, body string, now time.Time) error {
	if r.asyncCancel != nil {
		return r.halt(core.HaltEffects, "async effect already in flight", now)
	}
	stateDir := r.store.Dir()
	if err := effect.ReserveLease(stateDir, req.ID, now, asyncLeaseTTL); err != nil {
		return r.halt(core.HaltVeto, "reserve effect lease: "+err.Error(), now)
	}
	started := core.EffectStarted{ID: req.ID}
	nextSt, em, _ := r.sess.Preview([]core.Event{started})
	if err := r.store.AppendGroup([]core.Event{started}, em, true); err != nil {
		_ = effect.ReleaseLease(stateDir, req.ID)
		return fmt.Errorf("append effect started: %w", err)
	}
	r.sess.Commit(nextSt)
	ctx, cancel := context.WithCancel(context.Background())
	r.asyncCancel = cancel
	r.asyncWG.Add(1)
	go func() {
		defer r.asyncWG.Done()
		defer cancel()
		run := r.runEffect
		if run == nil {
			run = r.eff.RunContext
		}
		res := run(ctx, req, plan, body)
		r.asyncCh <- asyncCompletion{req: req, plan: plan, res: res}
	}()
	return nil
}

func (r *Runner) cancelAsync() {
	if r.asyncCancel != nil {
		r.asyncCancel()
	}
	if r.thinkCancel != nil {
		r.thinkCancel()
	}
}

// SettleAsync waits for any in-flight async effect goroutine to finish and
// drains its completion through the normal EffectDone path. Shutdown calls it
// before the terminal group / lock release so an effect cannot write after the
// loop ends or leave a stranded lease.
func (r *Runner) SettleAsync(now time.Time) error {
	if r.thinkCancel != nil {
		r.thinkCancel()
	}
	r.asyncWG.Wait()
	r.thinkWG.Wait()
	if err := r.drainThink(now); err != nil {
		return err
	}
	return r.drainAsync(now)
}

const maxThinkStat = int64(1_000_000_000)

func clampThinkStat(v int64) int64 {
	if v < 0 {
		return 0
	}
	if v > maxThinkStat {
		return maxThinkStat
	}
	return v
}

func validThinkStat(v int64) bool { return v >= 0 && v <= maxThinkStat }

func thinkEventForResult(id string, res think.Result) core.Event {
	if res.OK {
		confOK := !math.IsNaN(res.Confidence) && !math.IsInf(res.Confidence, 0) && res.Confidence >= 0 && res.Confidence <= 1
		planOK := len(res.Plan) <= core.PlanMaxSteps
		for _, step := range res.Plan {
			if !core.ValidPlanStep(step) {
				planOK = false
				break
			}
		}
		if res.GoalID != "" && !core.ValidOperatorID(res.GoalID) {
			planOK = false
		}
		if core.ValidLLMRecommendation(res.Recommendation) && confOK && core.ValidLLMReason(res.Reason) &&
			core.ValidLLMModel(res.Model) && core.ValidLLMPromptSHA256(res.PromptSHA256) && res.PromptSHA256 != "" &&
			validThinkStat(res.InputTokens) && validThinkStat(res.OutputTokens) && validThinkStat(res.DurationMs) && planOK {
			return core.ThinkCompleted{
				ID:             id,
				Recommendation: res.Recommendation,
				Confidence:     res.Confidence,
				Reason:         res.Reason,
				Plan:           res.Plan,
				GoalID:         res.GoalID,
				Model:          res.Model,
				PromptSHA256:   res.PromptSHA256,
				InputTokens:    res.InputTokens,
				OutputTokens:   res.OutputTokens,
				DurationMs:     res.DurationMs,
			}
		}
		res.Failure = core.LLMFailureSchema
		res.OK = false
	}
	failure := res.Failure
	if !core.ValidLLMFailure(failure) {
		failure = core.LLMFailureOther
	}
	model := res.Model
	if !core.ValidLLMModel(model) {
		model = ""
	}
	promptHash := res.PromptSHA256
	if promptHash != "" && !core.ValidLLMPromptSHA256(promptHash) {
		promptHash = ""
	}
	return core.ThinkFailed{
		ID:           id,
		Failure:      failure,
		Model:        model,
		PromptSHA256: promptHash,
		InputTokens:  clampThinkStat(res.InputTokens),
		OutputTokens: clampThinkStat(res.OutputTokens),
		DurationMs:   clampThinkStat(res.DurationMs),
	}
}

func (r *Runner) logThinkFailure(id, failure string) error {
	if !core.ValidLLMFailure(failure) {
		failure = core.LLMFailureOther
	}
	return r.logEvents([]core.Event{core.ThinkFailed{ID: id, Failure: failure}})
}

func (r *Runner) startThink(req core.ThinkRequested, now time.Time) error {
	if r.thinkInFlightID != "" {
		return r.logThinkFailure(req.ID, core.LLMFailureOther)
	}
	if r.thinker == nil {
		return r.logThinkFailure(req.ID, core.LLMFailureConfig)
	}
	prompt, err := think.BuildPromptFor(r.sess.St, r.cfg)
	if err != nil {
		return r.logThinkFailure(req.ID, core.LLMFailureConfig)
	}
	timeout := time.Duration(r.cfg.LLMTimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	r.thinkCancel = cancel
	r.thinkInFlightID = req.ID
	r.thinkWG.Add(1)
	go func() {
		defer r.thinkWG.Done()
		defer cancel()
		res := r.thinker.Think(ctx, prompt)
		r.thinkMu.Lock()
		r.thinkDone = append(r.thinkDone, thinkCompletion{req: req, res: res})
		r.thinkMu.Unlock()
	}()
	return nil
}

func (r *Runner) drainThink(now time.Time) error {
	for {
		r.thinkMu.Lock()
		if len(r.thinkDone) == 0 {
			r.thinkMu.Unlock()
			return nil
		}
		c := r.thinkDone[0]
		r.thinkDone = r.thinkDone[1:]
		if r.thinkInFlightID == c.req.ID {
			if r.thinkCancel != nil {
				r.thinkCancel()
				r.thinkCancel = nil
			}
			r.thinkInFlightID = ""
		}
		r.thinkMu.Unlock()
		if r.sess.St.Dead || r.sess.St.Mode == core.ModeHalt {
			continue
		}
		if err := r.logEvents([]core.Event{thinkEventForResult(c.req.ID, c.res)}); err != nil {
			return err
		}
	}
}

func (r *Runner) drainAsync(now time.Time) error {
drain:
	for {
		select {
		case c := <-r.asyncCh:
			if err := r.finishAsync(c, now); err != nil {
				return err
			}
		default:
			break drain
		}
	}
	return nil
}

func (r *Runner) finishAsync(c asyncCompletion, now time.Time) error {
	res := c.res
	r.asyncCancel = nil
	done := core.EffectDone{ID: c.req.ID, OK: res.OK, Path: res.Path, Hash: res.Hash, Reason: res.Reason, Type: c.req.Type, To: c.req.To, TaskHash: c.req.TaskHash}
	stateDir := r.store.Dir()
	// Release the reserve lease on EVERY terminal path, including append failures;
	// otherwise a stranded lease blocks a retry until boot clears it.
	defer func() { _ = effect.ReleaseLease(stateDir, c.req.ID) }()
	if res.Canceled && r.sess.St.Mode == core.ModeHalt {
		nextSt, em2, _ := r.sess.Preview([]core.Event{done})
		if err := r.store.AppendGroup([]core.Event{done}, em2, true); err != nil {
			return fmt.Errorf("append canceled async effect: %w", err)
		}
		r.sess.Commit(nextSt)
		return fmt.Errorf("halted: effect canceled")
	}
	if !res.OK {
		reason := core.HaltAppend
		if res.Denied {
			reason = core.HaltVeto
		}
		halt := core.Halted{Reason: reason}
		nextSt, em2, _ := r.sess.Preview([]core.Event{done, halt})
		if err := r.store.AppendGroup([]core.Event{done, halt}, em2, true); err != nil {
			return fmt.Errorf("append failed async effect + halt: %w", err)
		}
		r.sess.Commit(nextSt)
		return fmt.Errorf("halted: effect failed (%s)", res.Reason)
	}
	nextSt, em2, _ := r.sess.Preview([]core.Event{done})
	if err := r.store.AppendGroup([]core.Event{done}, em2, true); err != nil {
		return fmt.Errorf("append async done: %w", err)
	}
	r.sess.Commit(nextSt)
	_ = now
	return nil
}

// maybeRotate archives the active log segment once it reaches the configured
// record count or the log-size cap, logging SegmentArchived as the segment's
// final record, snapshotting the folded state atomically, and starting a fresh
// active log that continues from the snapshot head. Rotation happens at a
// settled tick boundary (before sensing/effects), so no effect plan straddles it.
func (r *Runner) maybeRotate() error {
	if r.cfg.SnapshotRecords <= 0 {
		return nil
	}
	// Never split an async effect's Planned/Started records across a snapshot
	// boundary: rotate only at a settled point with no effect in flight.
	if r.sess.St.ActiveEffectID != "" {
		return nil
	}
	overRecords := r.store.Records() >= uint64(r.cfg.SnapshotRecords)
	overBytes := r.cfg.MaxLogBytes > 0 && r.store.Bytes() >= r.cfg.MaxLogBytes
	if !overRecords && !overBytes {
		return nil
	}
	first := r.store.BaseSeq() + 1
	last := r.store.LastSeq() + 1
	records := int(r.store.Records()) + 1
	ev := core.SegmentArchived{
		Segment:  store.SegmentFileName(first, last),
		FirstSeq: first,
		LastSeq:  last,
		Records:  records,
	}
	nextSt, em, _ := r.sess.Preview([]core.Event{ev})
	if err := r.store.AppendGroup([]core.Event{ev}, em, true); err != nil {
		return fmt.Errorf("rotate archive record: %w", err)
	}
	r.sess.Commit(nextSt)
	cfgHash, err := r.cfg.Hash()
	if err != nil {
		return fmt.Errorf("rotate: config hash: %w", err)
	}
	snap := store.Snapshot{
		Version:    store.SnapshotVersion,
		Seq:        r.store.LastSeq(),
		Hash:       r.store.LastHash(),
		ConfigHash: cfgHash,
		State:      r.sess.St,
	}
	if err := r.store.Rotate(snap, r.cfg.ArchiveKeep); err != nil {
		return fmt.Errorf("rotate: %w", err)
	}
	r.warnedLogCap = false
	return nil
}

// clockDiverged reports whether the wall and monotonic intervals between two
// samples disagree by more than a second (system sleep or a wall-clock set).
// Synthetic test clocks carry no monotonic reading, so both intervals match.
func clockDiverged(wall, mono time.Duration) bool {
	d := wall - mono
	return d > time.Second || d < -time.Second
}

func stallThreshold(interval time.Duration) time.Duration {
	threshold := 2 * time.Second
	if twice := 2 * interval; twice > threshold {
		return twice
	}
	return threshold
}

// observeBudget is the degradation ladder: a tick whose work exceeded the budget
// logs a BudgetTrip and climbs a rung (coalesce -> defer perceive -> disable
// analysis -> halt); healthy ticks walk back down after DegradeRecoverTicks in a
// row, logging Recovered. It is reversible and never silent.
func (r *Runner) observeBudget(work time.Duration, now time.Time) error {
	if work > 100*time.Millisecond {
		warn(fmt.Sprintf("warning: slow tick %s (>100ms) at tick %d",
			work.Round(time.Millisecond), r.sess.St.TickCount),
			"tick", r.sess.St.TickCount, "work", work.String())
	}
	budget := r.workBudget
	if budget == 0 {
		budget = r.interval
	}
	if budget == 0 {
		return nil
	}
	if work > budget {
		return r.trip(work, budget, "over-budget", now)
	}
	if r.degradeLevel > 0 {
		healthy := r.healthyTicks + 1
		if healthy >= r.cfg.DegradeRecoverTicks {
			// mutate memory only after the append succeeds (no divergence on failure)
			next := r.degradeLevel - 1
			if err := r.logEvent(core.Recovered{Level: uint8(next)}, now); err != nil {
				return err
			}
			r.degradeLevel = next
			r.healthyTicks = 0
			return nil
		}
		r.healthyTicks = healthy
	}
	return nil
}

// NoteScheduleLag records a dropped scheduler grid slot (the shell fell more than
// one interval behind) as a logged BudgetTrip and climbs the same ladder.
func (r *Runner) NoteScheduleLag(late, budget time.Duration, now time.Time) error {
	if r.sess.St.Dead || r.sess.St.Mode == core.ModeHalt {
		return nil
	}
	if budget > 0 && late <= budget {
		return nil // within cadence: not a dropped grid slot
	}
	// Keep the shell rung synced with folded state (e.g. after an in-process
	// Resume) so a stale shell rung cannot skip or double-climb the ladder.
	r.degradeLevel = int(r.sess.St.DegLevel)
	return r.trip(late, budget, "scheduler-lag", now)
}

// trip logs a BudgetTrip and climbs one rung; reaching level 4 halts.
// The counter-only BudgetTrip and the rung-changing reaction ride in ONE
// fsynced group, so a crash or append failure cannot persist a trip without
// the coalesce/disable/halt response it triggered.
func (r *Runner) trip(work, budget time.Duration, reason string, now time.Time) error {
	tripEv := core.BudgetTrip{
		WorkMs:   work.Milliseconds(),
		BudgetMs: budget.Milliseconds(),
	}
	if r.degradeLevel >= maxDegradeLevel {
		r.cancelAsync()
		// Rung 4 is terminal until rescued: enforce the halt if a resume lifted the
		// mode without lowering the rung. Keep trip + halt in one group.
		if r.sess.St.Mode != core.ModeHalt {
			evs := []core.Event{tripEv, core.Halted{Reason: core.HaltBudget}}
			if err := r.logEvents(evs); err != nil {
				return fmt.Errorf("append rung-4 halt: %w", err)
			}
			return fmt.Errorf("halted: degradation ladder at rung 4 (%s)", reasonString(core.HaltBudget))
		}
		return r.logEvent(tripEv, now)
	}
	r.healthyTicks = 0
	next := r.degradeLevel + 1
	degraded := core.Degraded{Level: uint8(next), SinceMs: now.UnixMilli(), Reason: reason}
	if next >= maxDegradeLevel {
		r.cancelAsync()
		// Degraded{4} folds Mode=Halt in the reducer; trip, Degraded and the
		// terminal Halted record are one fsynced group.
		evs := []core.Event{tripEv, degraded, core.Halted{Reason: core.HaltBudget}}
		if err := r.logEvents(evs); err != nil {
			return fmt.Errorf("append rung-4 halt: %w", err)
		}
		r.degradeLevel = next
		return fmt.Errorf("halted: degradation ladder reached halt (%s)", reasonString(core.HaltBudget))
	}
	if err := r.logEvents([]core.Event{tripEv, degraded}); err != nil {
		return fmt.Errorf("append ladder trip: %w", err)
	}
	r.degradeLevel = next
	return nil
}

// logEvents appends shell-originated events as one fsynced group and folds them
// (and anything they emit) into the live session so live state matches the log.
func (r *Runner) logEvents(evs []core.Event) error {
	nextSt, em, _ := r.sess.Preview(evs)
	if err := r.store.AppendGroup(evs, em, true); err != nil {
		return err
	}
	r.sess.Commit(nextSt)
	return nil
}

// logEvent appends a single shell-originated event as its own fsynced group.
func (r *Runner) logEvent(ev core.Event, now time.Time) error {
	if err := r.logEvents([]core.Event{ev}); err != nil {
		return fmt.Errorf("append %s: %w", ev.Kind(), err)
	}
	return nil
}

func (r *Runner) halt(reason core.HaltReason, why string, now time.Time) error {
	r.cancelAsync()
	if r.sess.St.Mode == core.ModeHalt {
		return fmt.Errorf("halted: %s (%s)", why, reasonString(reason))
	}
	h := core.Halted{Reason: reason}
	nextSt, em, _ := r.sess.Preview([]core.Event{h})
	if err := r.store.AppendGroup([]core.Event{h}, em, true); err != nil {
		return fmt.Errorf("halt append: %w", err)
	}
	r.sess.Commit(nextSt)
	return fmt.Errorf("halted: %s (%s)", why, reasonString(reason))
}

func reasonString(r core.HaltReason) string {
	switch r {
	case core.HaltVeto:
		return "veto"
	case core.HaltCaps:
		return "caps"
	case core.HaltBudget:
		return "budget"
	case core.HaltAppend:
		return "append"
	case core.HaltCorruption:
		return "corruption"
	case core.HaltKillSwitch:
		return "killswitch"
	case core.HaltPerceive:
		return "perceive"
	case core.HaltEffects:
		return "effects"
	case core.HaltUnknown:
		return "unknown"
	default:
		return "unknown"
	}
}

func (r *Runner) render(req core.EffectRequested, now time.Time) (string, error) {
	st := r.sess.St
	ts := now.UTC().Format(time.RFC3339)
	if req.Type == core.WorldEffectRequest {
		if r.world == nil {
			return "", fmt.Errorf("no world adapter is configured")
		}
		// Closed adapter-rendered envelope: only validated ids/hashes/timestamp;
		// untrusted task content never enters an outbound request.
		return r.world.RenderRequest(req, st.OrganismID, ts)
	}
	switch req.KindName {
	case "noticed":
		return fmt.Sprintf("%s | noticed %s | felt energy_deficit=%.2f curiosity_deficit=%.2f | chose noticed | because novel item\n",
			ts, shortHash(st.LastNoticed), st.Energy.Deficit, st.Curiosity.Deficit), nil
	case "self":
		return fmt.Sprintf("%s | noticed self | felt energy_deficit=%.2f curiosity_deficit=%.2f | chose self | because idle\n",
			ts, st.Energy.Deficit, st.Curiosity.Deficit), nil
	case "reply":
		// Closed, templated envelope only: peer id, organism id, noticed hash and
		// timestamp. No perceived text/preview can enter an outbound message (P9).
		b, _ := json.Marshal(struct {
			From    string `json:"from"`
			To      string `json:"to"`
			Kind    string `json:"kind"`
			RefHash string `json:"ref_hash"`
			Ts      string `json:"ts"`
		}{
			From:    st.OrganismID,
			To:      core.NormalizePeer(req.To),
			Kind:    "reply-notice",
			RefHash: st.LastNoticed,
			Ts:      ts,
		})
		return string(b) + "\n", nil
	default:
		return fmt.Sprintf("%s | journal %s\n", ts, req.ID), nil
	}
}

func shortHash(h string) string {
	if len(h) > 12 {
		return h[:12]
	}
	return h
}

func containsHalt(evs []core.Event) bool {
	for _, e := range evs {
		if _, ok := e.(core.Halted); ok {
			return true
		}
	}
	return false
}

// coldScanTrip converts an over-budget Sense duration into a logged BudgetTrip
// (the cold-scan tier: bulk hashing is rare and logged, not a stall).
func coldScanTrip(d, budget time.Duration) (core.BudgetTrip, bool) {
	if budget <= 0 {
		budget = 100 * time.Millisecond
	}
	if d <= budget {
		return core.BudgetTrip{}, false
	}
	return core.BudgetTrip{WorkMs: d.Milliseconds(), BudgetMs: budget.Milliseconds()}, true
}

func warn(msg string, args ...any) {
	slog.New(slog.NewTextHandler(os.Stderr, nil)).Warn(msg, args...)
}
