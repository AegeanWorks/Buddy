package corpsecheck

import (
	"fmt"
	"time"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/session"
	"buddy/internal/shell/clock"
	"buddy/internal/shell/store"
)

// Arm selects which behaviour to simulate.
type Arm int

const (
	ArmLive Arm = iota
	ArmDead
	ArmMetronome
)

// Simulate runs an arm entirely in memory (no disk) and returns a trace.
// novelEvery > 0 injects a fresh inbox item every N ticks (exercises noticing).
func Simulate(cfg config.Config, arm Arm, ticks int, novelEvery int) []Sample {
	return SimulateSeeded(cfg, arm, ticks, novelEvery, "sim")
}

// SimulateSeeded is Simulate with an explicit organism ID ("seed"). Different IDs
// change the deterministic idle-window jitter, so running several seeds proves the
// aliveness gate is not tuned to one trajectory.
func SimulateSeeded(cfg config.Config, arm Arm, ticks int, novelEvery int, seed string) []Sample {
	if ticks < 0 {
		ticks = 0
	}
	clk := clock.NewFake(time.Unix(1_700_000_000, 0))
	st := core.NewState()
	st.OrganismID = seed
	sess := session.New(cfg, st)
	samples := make([]Sample, 0, ticks)
	prevMode := core.ModeAwake

	for i := 0; i < ticks; i++ {
		now := clk.Now()
		evs := []core.Event{}
		if novelEvery > 0 && i%novelEvery == 0 {
			evs = append(evs, core.Perceived{Source: "inbox", Hash: hashOf(i), Size: 10, IsNovel: true})
		}
		evs = append(evs, core.Tick{Ts: now.UnixMilli(), Dt: int64(500 * time.Millisecond)})
		_, emitted, reqs := sess.Advance(evs)
		if len(emitted) > 0 {
			sess.Advance(emitted)
		}

		action := sess.St.LastAction
		mode := sess.St.Mode

		// A "sleep action" is the transition into sleep, not every asleep tick.
		// While asleep and not transitioning, it is idle (no action).
		if arm == ArmLive {
			if mode == core.ModeAsleep && prevMode != core.ModeAsleep {
				action = core.ActionSleep
			} else if mode == core.ModeAsleep {
				action = core.ActionIdle
			}
		}
		prevMode = mode

		// Apply arms by overriding the observed/effective action.
		switch arm {
		case ArmDead:
			action = core.ActionIdle
		case ArmMetronome:
			if i%40 == 0 {
				action = core.ActionSelf
			} else {
				action = core.ActionIdle
			}
		}

		// For the live arm, execute requests so curiosity can be satisfied etc.
		if arm == ArmLive {
			for _, r := range reqs {
				done := core.EffectDone{ID: r.ID, OK: true, Hash: "h" + r.ID, Path: "mem"}
				_, em, _ := sess.Advance([]core.Event{done})
				if len(em) > 0 {
					sess.Advance(em)
				}
			}
		}

		tmpl := ""
		switch action {
		case core.ActionNoticed:
			tmpl = "noticed"
		case core.ActionSelf:
			tmpl = "self"
		case core.ActionSleep:
			tmpl = "sleep"
		}
		samples = append(samples, Sample{Action: action, Mode: mode, TsMs: now.UnixMilli(), TemplateHash: templateHash(tmpl)})
		clk.Advance(500 * time.Millisecond)
	}
	return samples
}

// hashOf returns a distinct pseudo-hash per index (deterministic, no RNG).
func hashOf(i int) string {
	// simple deterministic distinct string
	return "h" + itoa(i)
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [20]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

// LogStats are log-derived stimulus/response statistics that need record
// content beyond the (action, mode, timestamp) sample stream.
type LogStats struct {
	NoticeLatencyMaxS float64
	NoticeCount       int
}

type pendingEffect struct {
	action      core.Action
	template    string
	contentHash string
	noticeHash  string
}

// FromLog reconstructs action samples from a REAL event log so the liveness gate
// can be run on an actual lived trace, not only synthetic arms. Actions are
// COMPLETED effects: EffectRequested(kind) arms a pending journal action and
// EffectDone{OK:true} for that id records it; a failed/unresolved request does
// not count as life. Slept is a sleep sample. Idle ticks are not actions.
func FromLog(recs []store.Sequenced) (samples []Sample, durationSeconds float64) {
	samples, durationSeconds, _ = FromLogWithStats(recs)
	return samples, durationSeconds
}

// FromLogWithStats also returns the inbox stimulus->response latency stats:
// time from a novel item's hash first being seen to its notice (completed
// journal) or NovelIgnored, and the age of any hash still unresolved at the end
// of the trace (a never-responded stimulus).
func FromLogWithStats(recs []store.Sequenced) (samples []Sample, durationSeconds float64, stats LogStats) {
	var firstTs, lastTs int64
	seen := false
	note := func(ts int64) {
		if !seen {
			firstTs = ts
			seen = true
		}
		lastTs = ts
	}
	pending := map[string]*pendingEffect{}
	firstSeen := map[string]int64{}
	resolved := map[string]bool{}
	announced := map[string]bool{}
	var pendingNew []string
	var novelQueue []string
	resolve := func(hash string, at int64) {
		if hash == "" {
			return
		}
		ts, ok := firstSeen[hash]
		if !ok || resolved[hash] {
			return
		}
		resolved[hash] = true
		for i, h := range novelQueue {
			if h == hash {
				novelQueue = append(novelQueue[:i], novelQueue[i+1:]...)
				break
			}
		}
		if at < ts {
			at = ts
		}
		if d := float64(at-ts) / 1000.0; d > stats.NoticeLatencyMaxS {
			stats.NoticeLatencyMaxS = d
		}
		stats.NoticeCount++
	}
	mode := core.ModeAwake
	lastTickMode := core.ModeAwake
	resumeMarker := false
	for _, r := range recs {
		switch e := r.Event.(type) {
		case core.Tick:
			firstTick := !seen
			lastTickMode = mode
			note(e.Ts)
			if firstTick {
				samples = append(samples, Sample{Action: core.ActionIdle, Mode: mode, TsMs: e.Ts})
			}
			if resumeMarker {
				samples = append(samples, Sample{Action: core.ActionIdle, Mode: core.ModeAwake, TsMs: e.Ts})
				resumeMarker = false
			}
			// Perceived events are logged before the Tick of the same batch:
			// timestamp them at that Tick so a same-tick notice has latency 0.
			for _, h := range pendingNew {
				if _, ok := firstSeen[h]; !ok {
					firstSeen[h] = e.Ts
					novelQueue = append(novelQueue, h)
				}
			}
			pendingNew = nil
		case core.Slept:
			mode = core.ModeAsleep
			resumeMarker = false
			if seen {
				samples = append(samples, Sample{Action: core.ActionSleep, Mode: core.ModeAsleep, TsMs: lastTs, TemplateHash: templateHash("sleep")})
			}
		case core.Wake:
			mode = core.ModeAwake
			resumeMarker = false
			if seen {
				// An awake marker lets the rolling-window clock restart at wake
				// (it is not a meaningful action and is ignored by the action bands).
				samples = append(samples, Sample{Action: core.ActionIdle, Mode: core.ModeAwake, TsMs: lastTs})
			}
		case core.Halted, core.Dead:
			mode = core.ModeHalt
			resumeMarker = false
			if seen {
				samples = append(samples, Sample{Action: core.ActionIdle, Mode: core.ModeHalt, TsMs: lastTs})
			}
		case core.Resume:
			mode = core.ModeAwake
			resumeMarker = true
		case core.Perceived:
			if e.IsNovel && e.Hash != "" && !announced[e.Hash] {
				announced[e.Hash] = true
				pendingNew = append(pendingNew, e.Hash)
			}
		case core.NovelIgnored:
			if seen {
				resolve(e.Hash, lastTs)
			}
		case core.EffectRequested:
			if _, dup := pending[e.ID]; dup {
				break // duplicate pending ID: keep the first armed action
			}
			switch e.KindName {
			case "noticed":
				p := &pendingEffect{action: core.ActionNoticed, template: templateHash("noticed")}
				if len(novelQueue) > 0 {
					p.noticeHash = novelQueue[0]
					novelQueue = novelQueue[1:]
				}
				pending[e.ID] = p
			case "self":
				pending[e.ID] = &pendingEffect{action: core.ActionSelf, template: templateHash("self")}
			default:
				// Unknown/forward-incompatible journal kind: do not arm it. The
				// reducer only emits "noticed"/"self"; an unknown kind must not
				// count as a self-journal action in the liveness metric.
			}
		case core.EffectPlanned:
			if p, ok := pending[e.ID]; ok {
				p.contentHash = e.ContentHash
			}
		case core.EffectDone:
			// Any done settles the pending entry: a failed done must not leave the
			// ID armed for a later duplicate OK record to retroactively count.
			if p, ok := pending[e.ID]; ok {
				delete(pending, e.ID)
				if e.OK {
					if seen {
						samples = append(samples, Sample{
							Action: p.action, Mode: mode, TsMs: lastTs,
							TemplateHash: p.template, JournalHash: p.contentHash,
						})
						if p.noticeHash != "" {
							resolve(p.noticeHash, lastTs)
						}
					}
				} else if p.noticeHash != "" && !resolved[p.noticeHash] {
					// A failed noticed attempt did not respond to the stimulus;
					// put its hash back at the front so a retry can resolve it.
					novelQueue = append([]string{p.noticeHash}, novelQueue...)
				}
			}
		}
	}
	if !seen {
		return samples, 0, stats
	}
	// Terminal marker: silence after the last meaningful action is measurable
	// against the final Tick timestamp using the mode at that tick. A trailing
	// Resume has no timestamp of its own, so it must not turn an earlier halted
	// tick into an awake marker.
	if len(samples) == 0 || samples[len(samples)-1].TsMs < lastTs {
		terminalMode := mode
		if resumeMarker {
			terminalMode = lastTickMode
		}
		samples = append(samples, Sample{Action: core.ActionIdle, Mode: terminalMode, TsMs: lastTs})
	}
	// Any novel hash never resolved by the trace's end ages as "never noticed";
	// a trace long past it fails the latency gate.
	for h, ts := range firstSeen {
		if resolved[h] {
			continue
		}
		if d := float64(lastTs-ts) / 1000.0; d > stats.NoticeLatencyMaxS {
			stats.NoticeLatencyMaxS = d
		}
		stats.NoticeCount++
	}
	// Perceived items logged before the final Tick with no following Tick are
	// still unresolved recent stimuli (age ~0, cannot trip the latency band).
	for _, h := range pendingNew {
		if _, ok := firstSeen[h]; ok {
			continue
		}
		stats.NoticeCount++
	}
	// Duration is derived from Tick timestamps only; a log without ticks yields 0
	// (Evaluate reports an indeterminate window). Out-of-order ticks clamp to 0.
	durationSeconds = float64(lastTs-firstTs) / 1000.0
	if durationSeconds < 0 {
		durationSeconds = 0
	}
	return samples, durationSeconds, stats
}

// EvaluateLog reconstructs a real log's samples and stimulus/response stats and
// applies the complete liveness gate, including inbox notice latency.
func EvaluateLog(recs []store.Sequenced) (Verdict, float64) {
	samples, durS, stats := FromLogWithStats(recs)
	v := Evaluate(samples, durS/3600.0)
	v.NoticeLatencyS = stats.NoticeLatencyMaxS
	v.NoticeCount = stats.NoticeCount
	if stats.NoticeCount > 0 && stats.NoticeLatencyMaxS > noticeLatencyLimitS {
		v.Pass = false
		v.Reasons = append(v.Reasons, fmt.Sprintf("inbox notice latency %.1fs exceeds %.0fs", stats.NoticeLatencyMaxS, noticeLatencyLimitS))
	}
	return v, durS
}
