package core

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"

	"buddy/internal/attention"
	"buddy/internal/config"
	"buddy/internal/drives"
	"buddy/internal/habitat"
	"buddy/internal/machine"
)

const (
	journalRefCap       = 3
	appliedIDCap        = 256
	energySetpoint      = 0.2
	curiositySetpoint   = 0.0
	noveltyHalfLifeS    = 3600.0
	curiositySatisfyAmt = 0.3
	// Workspace result feedback: matched success mildly satisfies curiosity,
	// matched failure mildly frustrates it (raises inspection drive). Both are
	// bounded and deterministic so replay matches live behavior.
	worldResultSatisfyAmt = 0.1
	worldFailureCuriosity = 0.05
)

func validCommitted(e Committed) bool {
	if math.IsNaN(e.DeadlineS) || math.IsInf(e.DeadlineS, 0) || e.DeadlineS < 0 {
		return false
	}
	switch e.Action {
	case ActionNoticed:
		return e.Target != ""
	case ActionSelf:
		return e.Target == "self"
	default:
		return false
	}
}

func isLogOnlyKind(kind string) bool {
	return kind == "EffectRequested" || kind == "PredictionChecked"
}

// validPolicyDecision checks a PolicyDecision record before it may fold into
// LLMState/Plan: closed think id / proposal / action / reason / effect, valid
// plan-step identity, and consistent applied flags. Invalid records are state
// no-ops.
func validPolicyDecision(e PolicyDecision) bool {
	if !ValidThinkID(e.ThinkID) || !ValidLLMRecommendation(e.Proposal) ||
		!ValidPolicyAction(e.Action) || !ValidPolicyReason(e.Reason) || !ValidEffectName(e.Effect) {
		return false
	}
	if e.PlanID != "" {
		if !ValidPlanID(e.PlanID) || e.StepIndex < 0 || e.Action == PolicyActionPlan {
			return false
		}
	}
	if e.Applied {
		if e.Reason != PolicyReasonOK || e.Action == "" || e.Action == LLMRecommendationAbstain {
			return false
		}
		if e.Action == PolicyActionPlan {
			return e.Effect == "" && e.PlanID == ""
		}
		switch e.Action {
		case LLMRecommendationSelf, LLMRecommendationJournal:
			if e.Effect != "write-journal" {
				return false
			}
		case LLMRecommendationReply:
			if e.Effect != "write-message" {
				return false
			}
		case LLMRecommendationWorldRequest:
			if e.Effect != WorldEffectRequest {
				return false
			}
		case LLMRecommendationNoticed:
			if e.Effect != "write-journal" && e.Effect != "write-message" && e.Effect != WorldEffectRequest {
				return false
			}
		default:
			if e.Effect != "" {
				return false
			}
		}
		if e.PlanID != "" && e.Action != e.Proposal {
			return false
		}
		return true
	}
	if e.Action != "" || e.Effect != "" || e.Reason == PolicyReasonOK {
		return false
	}
	if e.PlanID != "" {
		// A rejected plan step is a step-scoped decision; an adoption rejection
		// never carries a plan id and cannot carry step_index-only fields.
		if e.StepIndex < 0 {
			return false
		}
	}
	return true
}

// modeNext routes every Mode transition through the explicit ordered table in
// internal/machine, the single source of truth for mode changes.
func modeNext(from Mode, trig machine.Trigger) Mode {
	if to, ok := machine.Next(machine.Mode(from), trig); ok {
		return Mode(to)
	}
	return from
}

func Reduce(cfg config.Config, st State, evs []Event) (State, []Event, []EffectRequested) {
	// Copy-on-write clone: scalar fields are copied with the struct value; the
	// bounded maps/slices (Seen, SeenOrder, AppliedIDs, AppliedOrder, JournalRefs)
	// are shared until an event that mutates them (novel Perceived, applied
	// EffectDone) triggers the deep clone. Idle Tick batches allocate nothing.
	s := st
	cloned := false
	ensureClone := func() {
		if cloned {
			return
		}
		// Clone ONLY the aliasable collections from the current state and attach
		// them to s, preserving scalar mutations made earlier in the batch
		// (Genesis ids, tick counters, planned, ...).
		c := s.Clone()
		s.Seen, s.SeenOrder = c.Seen, c.SeenOrder
		s.AppliedIDs, s.AppliedOrder = c.AppliedIDs, c.AppliedOrder
		s.JournalRefs = c.JournalRefs
		s.Goals = c.Goals
		s.LastDreamRefs = c.LastDreamRefs
		s.Peers = c.Peers
		s.Memories = c.Memories
		s.LLM = c.LLM
		s.Habitat = c.Habitat
		s.World = c.World
		s.Plan = c.Plan
		cloned = true
	}
	ensureLLM := func() *LLMState {
		ensureClone()
		if s.LLM == nil {
			s.LLM = &LLMState{}
		}
		return s.LLM
	}
	var emitted []Event
	var effects []EffectRequested
	emit := func(e Event) { emitted = append(emitted, e) }
	commitmentResolved := false
	resolveCommitment := func(reason string) {
		if s.CommitmentActive && !commitmentResolved {
			action, target := s.CommitmentAction, s.CommitmentTarget
			s.CommitmentActive = false
			s.CommitmentAction = ActionIdle
			s.CommitmentTarget = ""
			s.CommitmentDeadlineS = 0
			s.CommitmentsBroken++
			commitmentResolved = true
			emit(CommitmentBroken{Action: action, Target: target, Reason: reason})
		}
	}
	// Batch-local plan view: emitted policy/plan records fold only after the
	// input loop, so step advancement is mirrored here between Ticks in the same
	// batch. localPlanSynced=false whenever a folded input event mutates s.Plan,
	// forcing the next Tick to re-sync from authoritative state.
	var localPlan *localPlanView
	localPlanSynced := false
	pendingPlanBody := (*planBodyRequest)(nil)
	halt := func(reason string) {
		resolveCommitment(reason)
		if s.LLM != nil && s.LLM.Pending {
			ensureClone()
		}
		cleared := ""
		if s.Plan != nil && ValidPlanID(s.Plan.ID) {
			cleared = s.Plan.ID
			emit(PlanCleared{ID: s.Plan.ID, Reason: PlanClearHalted})
		}
		if localPlan != nil && localPlan.id != cleared && ValidPlanID(localPlan.id) {
			emit(PlanCleared{ID: localPlan.id, Reason: PlanClearHalted})
		}
		localPlan = nil
		localPlanSynced = false
		pendingPlanBody = nil
		if WorldSourceEnabled(s.PendingSource, cfg) && s.PendingNotice != "" && ValidTaskHash(s.PendingNotice) {
			// An undelivered addressed world task is re-queued instead of
			// dropped when the organism halts before deliberating it.
			ensureClone()
			if s.World == nil {
				s.World = &WorldState{}
			}
			s.enqueueWorkspaceTask(s.PendingNotice, true)
		}
		s.enterHalt()
	}
	supersedeCommitment := func() { resolveCommitment("superseded") }
	// commitNotice selects a notice commitment. Re-selecting the notice that is
	// already the active commitment is a no-op: replaying a log where Committed
	// was folded before the Tick must not break and re-commit the same target.
	// The slot itself is opened when the emitted Committed record folds, which
	// keeps batch-only input folds and persisted-log replay identical (a real log
	// always carries the Committed record between Tick groups, and the runner
	// folds emitted records via Session.Preview before the next Tick).
	commitNotice := func(target string) {
		if s.CommitmentActive && s.CommitmentAction == ActionNoticed && s.CommitmentTarget == target {
			return
		}
		supersedeCommitment()
		emit(Committed{Action: ActionNoticed, Target: target, DeadlineS: s.AwakeSeconds + commitTimeoutSeconds(cfg)})
	}

	// topItem selection: among this tick's perceived items that clear the notice
	// threshold, the alert is the argmax novelty (tie -> oldest, i.e. first in
	// event order). Candidates are resolved at the Tick event (or at the end of
	// the batch when no Tick follows). Items that are not picked are emitted as
	// NovelIgnored (visible, never silently dropped).
	type noticeCandidate struct {
		hash   string
		sal    float64
		from   string
		source string
	}
	var noticed []noticeCandidate
	promoteQueued := func() bool {
		worldSource := WorldSourceForAdapter(cfg.WorldAdapter)
		// An in-flight effect owns the commitment slot: promoting the next queued
		// task now would supersede its commitment and let the in-flight completion
		// resolve the wrong target. Queued tasks wait for the next Tick after the
		// effect resolves.
		if s.Mode == ModeHalt || s.Dead || s.PendingNotice != "" || s.ActiveEffectID != "" || worldSource == "" {
			return false
		}
		if s.World == nil || len(s.World.Queued) == 0 {
			return false
		}
		ensureClone()
		hash := s.World.Queued[0]
		copy(s.World.Queued, s.World.Queued[1:])
		s.World.Queued = s.World.Queued[:len(s.World.Queued)-1]
		s.PendingNotice = hash
		s.PendingFrom = ""
		s.PendingSource = worldSource
		s.LastNoticed = hash
		commitNotice(hash)
		return true
	}
	applyTopNotice := func(allowQueued bool) {
		// Addressed workspace tasks get the notice slot first (oldest queued),
		// so a pending notice or same-batch inbox item cannot silently drop them.
		// Queued promotion is only allowed on a Tick (or a tick-less Perceived
		// batch); the post-loop pass after a Tick must not promote a second
		// queued task while the first task's commitment/effect is still pending.
		if allowQueued && promoteQueued() {
			for _, c := range noticed {
				emit(NovelIgnored{Hash: c.hash, Salience: c.sal})
			}
			noticed = noticed[:0]
			return
		}
		if len(noticed) == 0 {
			return
		}
		pick := noticed[0] // all candidates are newly seen (novelty 1.0): oldest wins
		if s.Mode == ModeHalt {
			// Halted in this batch (e.g. sensed Halted{HaltCaps}): nothing may claim
			// a notice; candidates stay VISIBLE as NovelIgnored (never silently
			// dropped).
			for _, c := range noticed {
				emit(NovelIgnored{Hash: c.hash, Salience: c.sal})
			}
			noticed = noticed[:0]
			return
		}
		if s.PendingNotice == "" {
			s.PendingNotice = pick.hash
			s.PendingFrom = pick.from
			s.PendingSource = pick.source
			s.LastNoticed = pick.hash
			for _, c := range noticed[1:] {
				emit(NovelIgnored{Hash: c.hash, Salience: c.sal})
			}
			// Voluntary commitment slot: selecting a notice commits to journaling it
			// (awake-clock deadline; sleep does not count). The slot is opened
			// inline and by folding Committed, and resolved by CommitmentKept/Broken.
			commitNotice(pick.hash)
		} else {
			// An earlier notice is still pending (e.g. preserved through sleep):
			// keep it and make the losers visible instead of overwriting it.
			for _, c := range noticed {
				emit(NovelIgnored{Hash: c.hash, Salience: c.sal})
			}
		}
		noticed = noticed[:0]
	}

	lastTickIdx := -1
	sawPerceived := false
	for i, ev := range evs {
		switch ev.(type) {
		case Tick:
			lastTickIdx = i
		case Perceived:
			sawPerceived = true
		}
	}
	habitatDecisionIdx := -1
	policyBodyDeferred := false
	bodyDecisionRan := false
	// policyConsumedLocal tracks a think id whose PolicyDecision was emitted
	// earlier in this batch (folded only in the emitted pass), so multi-Tick
	// batches cannot consume the same advice twice. LLMState policy counters
	// and plan advancement are folded from logged records, keeping full-log
	// replay independent of batch boundaries.
	policyConsumedLocal := ""
	insertEmitted := func(idx int, ev Event) {
		if idx < 0 || idx > len(emitted) {
			idx = len(emitted)
		}
		emitted = append(emitted, nil)
		copy(emitted[idx+1:], emitted[idx:])
		emitted[idx] = ev
	}
	for i, ev := range evs {
		switch e := ev.(type) {
		case Genesis:
			if s.OrganismID == "" {
				s.OrganismID = e.OrganismID
			}
			if s.SoftIdentity == "" {
				s.SoftIdentity = e.SoftIdentity
			}
			if cfg.HabitatEnabled && s.Habitat == nil {
				h := habitat.New()
				s.Habitat = &h
			}

		case Perceived:
			if s.Mode == ModeHalt {
				// Halted in this same batch: ignore later perceptions so nothing
				// perceived after a halt can claim a notice or touch counters.
				break
			}
			if e.Hash == "" {
				break
			}
			if e.Classification == "sensitive_unclassified" {
				s.SensitiveIngest++
			}
			from := ""
			source := ""
			if e.Source == "social" {
				// Social interaction record: only sanitized peer metadata and counts
				// persist; message text/preview never enters the log or state (P9).
				from = NormalizePeer(e.From)
				ensureClone()
				s.SocialReceived++
				s.LastPeer = from
				s.LastPeerHash = e.Hash
				s.recordPeerReceived(from, s.TickCount)
			} else if IsWorldSource(e.Source) && WorldSourceEnabled(e.Source, cfg) {
				// World adapter task: addressed stimulus, untrusted content; only
				// its hash identifies it. The source must match the configured
				// adapter; a mismatched-source event is treated as ambient.
				source = e.Source
			}
			if e.IsNovel {
				ensureClone() // Seen/SeenOrder are mutated below based on seenBefore
				// Only claim it if it is a newly-seen hash (not in the LRU) and salient.
				_, seenBefore := s.Seen[e.Hash]
				if !seenBefore {
					if s.Seen == nil {
						s.Seen = map[string]uint64{}
					}
					s.SeenOrder = append(s.SeenOrder, e.Hash)
					if len(s.SeenOrder) > cfg.SeenLRUCap {
						drop := s.SeenOrder[0]
						s.SeenOrder = s.SeenOrder[1:]
						delete(s.Seen, drop)
					}
					s.Seen[e.Hash] = s.TickCount
				} else {
					// True LRU: promote a re-sighted hash to the tail so hot hashes
					// are not evicted ahead of one-shot cold ones.
					for i, h := range s.SeenOrder {
						if h == e.Hash {
							copy(s.SeenOrder[i:], s.SeenOrder[i+1:])
							s.SeenOrder[len(s.SeenOrder)-1] = e.Hash
							break
						}
					}
					s.Seen[e.Hash] = s.TickCount
				}
				novelty := 1.0
				if seenBefore {
					novelty = 0.0
				}
				mismatch := attention.Mismatch(s.Energy.Deficit, energySetpoint, s.Curiosity.Deficit, curiositySetpoint)
				// Boredom makes novelty salient: the novelty term is scaled by the
				// curiosity deficit. A satisfied organism ignores novelty; a bored one
				// notices it. Without this, novelty alone cleared noticeThr and the
				// curiosity drive was decorative (ablation delta == 0).
				sal := attention.Salience(cfg.WMismatch, mismatch, cfg.WNovelty, novelty*s.Curiosity.Deficit)
				// Only a NEWLY-seen hash may be claimed: a repeat (seenBefore, novelty 0)
				// must not be re-noticed just because mismatch alone clears a lowered
				// threshold, and must not overwrite LastNoticed. Salient new items are
				// candidates for topItem; the argmax novelty (tie -> oldest) is chosen
				// at the Tick, not the last one seen.
				//
				// Addressed workspace tasks bypass the salience threshold when the
				// adapter is enabled: a task handed to the organism must be answered
				// even when its ambient curiosity drive is momentarily satisfied. They
				// enter the bounded addressed queue (promoted oldest-first when the
				// notice slot is free) rather than the ambient candidate list, so a
				// pending notice or same-batch inbox item cannot drop them; queue
				// overflow is still visible as NovelIgnored.
				addressed := source != ""
				if !seenBefore && addressed {
					if ValidTaskHash(e.Hash) {
						if s.World == nil {
							s.World = &WorldState{}
						}
						if !s.enqueueWorkspaceTask(e.Hash, false) {
							emit(NovelIgnored{Hash: e.Hash, Salience: sal})
						}
					} else {
						// An addressed world task must carry a valid task hash;
						// an invalid one is never noticed as a world task (its
						// deliberation would emit an illegal world-request).
						emit(NovelIgnored{Hash: e.Hash, Salience: sal})
					}
				} else if !seenBefore && sal >= s.noticeThreshold(cfg) {
					noticed = append(noticed, noticeCandidate{hash: e.Hash, sal: sal, from: from, source: source})
				} else {
					emit(NovelIgnored{Hash: e.Hash, Salience: sal})
				}
			}

		case NovelIgnored:
			s.NovelIgnoredCount++

		case EffectPlanned:
			s.Planned++

		case EffectStarted:
			if e.ID == "" || s.ActiveEffectID != "" {
				break
			}
			s.EffectsStarted++
			s.ActiveEffectID = e.ID

		case OutcomeUnknown:
			s.OutcomesUnknown++
			if s.ActiveEffectID == e.ID {
				s.ActiveEffectID = ""
			}
			halt("outcome-unknown")

		case EffectDone:
			// Idempotent per effect ID: a duplicate EffectDone (e.g. from a
			// duplicated/corrupt log tail) must not double-count the journal,
			// re-satisfy curiosity or reset idle again. An empty/missing ID is never
			// used as a dedupe key (two ID-less completions must both apply).
			if e.ID != "" && s.AppliedIDs[e.ID] {
				break // duplicate (read-only check before cloning)
			}
			if s.ActiveEffectID == e.ID {
				s.ActiveEffectID = ""
			}
			ensureClone()
			if e.ID != "" {
				if s.AppliedIDs == nil {
					s.AppliedIDs = map[string]bool{}
				}
				s.AppliedIDs[e.ID] = true
				s.AppliedOrder = append(s.AppliedOrder, e.ID)
				if len(s.AppliedOrder) > appliedIDCap {
					drop := s.AppliedOrder[0]
					s.AppliedOrder = s.AppliedOrder[1:]
					delete(s.AppliedIDs, drop)
				}
			}
			if !e.OK {
				// Any failed effect — live or boot-orphaned — is terminal in replay
				// too, so a crash that persisted the failed EffectDone but lost the
				// trailing Halted record cannot leave the organism awake.
				halt("effect-failed")
			}
			if e.OK {
				if e.Type == WorldEffectRequest {
					// World request artifact written: track the bounded outstanding
					// request so a later matched WorldResult can fold its outcome. It is
					// not a journal effect (JournalRefs/JournalCount unaffected).
					if s.World == nil {
						s.World = &WorldState{}
					}
					s.World.Submitted++
					if ValidEffectID(e.ID) && ValidTaskHash(e.TaskHash) {
						dup := false
						for _, p := range s.World.Pending {
							if p.ID == e.ID {
								dup = true
								break
							}
						}
						if !dup {
							if len(s.World.Pending) >= WorldPendingCap {
								copy(s.World.Pending, s.World.Pending[1:])
								s.World.Pending = s.World.Pending[:WorldPendingCap-1]
							}
							s.World.Pending = append(s.World.Pending, WorldPending{ID: e.ID, TaskHash: e.TaskHash})
						}
						// A submitted request answers its task: drop any still-queued
						// copy of the same task hash (e.g. a forged/out-of-order
						// EffectDone before the task was promoted) so pending and
						// queued never duplicate and the task is not requested twice.
						if len(s.World.Queued) > 0 {
							kept := s.World.Queued[:0]
							for _, q := range s.World.Queued {
								if q != e.TaskHash {
									kept = append(kept, q)
								}
							}
							s.World.Queued = kept
						}
					}
				} else if e.Type == "write-message" {
					// Social reply succeeded: count sent interaction and peer reply; it
					// is not a journal effect (JournalRefs/JournalCount unaffected).
					s.SocialSent++
					if e.To != "" {
						s.recordPeerSent(NormalizePeer(e.To))
					}
				} else {
					s.JournalCount++
					s.JournalRefs = append(s.JournalRefs, Ref{Hash: e.Hash, Seq: s.TickCount})
					if len(s.JournalRefs) > journalRefCap {
						s.JournalRefs = s.JournalRefs[len(s.JournalRefs)-journalRefCap:]
					}
				}
				s.IdleTicks = 0
				s.IdleSeconds = 0
				s.IdleWindowS = 0
				if s.LastAction == ActionNoticed {
					s.Curiosity.Deficit = drives.SatisfyCuriosity(s.Curiosity.Deficit, curiositySatisfyAmt)
				}
				if s.CommitmentActive {
					action, target := s.CommitmentAction, s.CommitmentTarget
					s.CommitmentActive = false
					s.CommitmentAction = ActionIdle
					s.CommitmentTarget = ""
					s.CommitmentDeadlineS = 0
					s.CommitmentsKept++
					commitmentResolved = true
					emit(CommitmentKept{Action: action, Target: target})
				}
			}

		case WorldResult:
			// World adapter result feedback: state-affecting ONLY when a world
			// adapter is configured, the organism is live, the result fields are
			// valid and they match an outstanding submitted request id+task hash.
			// Anything else (forged, stale, duplicate, malformed) is a state no-op.
			if WorldSourceForAdapter(cfg.WorldAdapter) == "" || s.World == nil || s.Mode == ModeHalt || s.Dead {
				break
			}
			if !ValidEffectID(e.RequestID) || !ValidTaskHash(e.TaskHash) || !ValidWorldResultCode(e.Code) {
				break
			}
			idx := -1
			for i, p := range s.World.Pending {
				if p.ID == e.RequestID && p.TaskHash == e.TaskHash {
					idx = i
					break
				}
			}
			if idx < 0 {
				break
			}
			ensureClone()
			copy(s.World.Pending[idx:], s.World.Pending[idx+1:])
			s.World.Pending = s.World.Pending[:len(s.World.Pending)-1]
			s.World.Results++
			s.World.LastResultCode = e.Code
			if e.OK {
				s.World.OK++
				s.Curiosity.Deficit = drives.SatisfyCuriosity(s.Curiosity.Deficit, worldResultSatisfyAmt)
			} else {
				s.World.Failed++
				s.Curiosity.Deficit = math.Min(1, s.Curiosity.Deficit+worldFailureCuriosity)
			}

		case Tick:
			if s.Mode == ModeHalt {
				// Halted in this same batch (e.g. a sensed Halted{HaltCaps}): a
				// trailing Tick must not advance counts or arm work after the halt.
				break
			}
			s.TickCount++
			timedOutThink := false
			if s.LLM != nil && s.LLM.Pending && e.Ts > s.LLM.DeadlineMs {
				emit(ThinkTimedOut{ID: s.LLM.PendingID})
				timedOutThink = true
			}
			dt := e.Dt
			if dt < 0 {
				dt = 0
			}
			if dt > cfg.DtCapNs {
				dt = cfg.DtCapNs
				emit(ClockJump{Dt: e.Dt})
			}
			dtSec := float64(dt) / 1e9
			s.LivedSeconds += dtSec
			habitatBroken := false
			if cfg.HabitatEnabled {
				cur := habitat.New()
				existing := s.Habitat
				if existing != nil {
					cur = *existing
					habitatBroken = !habitat.Valid(cur)
				}
				next := habitat.Advance(cur, dtSec, cfg.TimeScale, s.Mode == ModeAwake)
				// Replace the pointer when the state was invalid even if Advance's
				// repair is numerically equal (e.g. -0.0 -> +0.0, which Go struct
				// equality treats as equal), or the repaired state would never persist.
				if existing == nil || habitatBroken || next != cur {
					s.Habitat = &next
				}
			}
			// Awake-only time for the tuning window; also pause the window clock
			// while optional analysis is disabled (level >= 3) so degraded time
			// cannot dilute the measured tempo after recovery. A level reached
			// during this tick (logged after Reduce) takes effect next tick.
			if s.Mode == ModeAwake && s.DegLevel < 3 {
				s.AwakeSeconds += dtSec
			}

			// Commitment deadline: while awake, an intention that outlives its
			// awake-seconds deadline is broken (visible, not silent). A pending
			// noticed commitment abandons its pending notice so the organism can
			// attend to a fresh item instead of looping on an unreachable one.
			if s.CommitmentActive && s.Mode == ModeAwake && s.AwakeSeconds >= s.CommitmentDeadlineS {
				if s.CommitmentAction == ActionNoticed && s.PendingNotice == s.CommitmentTarget {
					if WorldSourceEnabled(s.PendingSource, cfg) && ValidTaskHash(s.PendingNotice) {
						ensureClone()
						if s.World == nil {
							s.World = &WorldState{}
						}
						s.enqueueWorkspaceTask(s.PendingNotice, true)
					}
					s.PendingNotice = ""
					s.PendingFrom = ""
					s.PendingSource = ""
				}
				resolveCommitment("deadline")
			}

			// Resolve topItem for any perceived items in this tick before deliberation.
			applyTopNotice(true)

			meaningful := ActionIdle
			didMeaningful := false

			switch s.Mode {
			case ModeAwake:
				// Curiosity deficit rises with time (boredom) and is satisfied by
				// novelty. There is no separate idle-decay: boredom is the rise, so a
				// deprivation period correctly saturates the drive rather than damping
				// it (the old decay fought the rate and was contradictory).
				s.Energy.Deficit, s.Curiosity.Deficit = drives.StepAwake(
					s.Energy.Deficit, s.Curiosity.Deficit, dtSec,
					cfg.EnergyRate, cfg.CuriosityRate, cfg.TimeScale)
				if s.Energy.Deficit > cfg.EnergySleepAt {
					s.Mode = modeNext(s.Mode, machine.TrigEnergyHigh)
					s.AsleepSeconds = 0
					s.SleepCount++
					s.NextDreamS = cfg.DreamEveryS
					s.LastAction = ActionSleep
					meaningful = ActionSleep
					didMeaningful = true
					emit(Slept{Energy: s.Energy.Deficit})
				}
			case ModeAsleep:
				s.Energy.Deficit = drives.RestoreAsleep(s.Energy.Deficit, dtSec, cfg.AsleepRestorePerSec, cfg.TimeScale)
				s.AsleepSeconds += dtSec
				// Wake when rested OR when the max-sleep watchdog fires — it can never
				// sleep forever, even if the restore rate is misconfigured to zero.
				if s.Energy.Deficit <= cfg.WakeThreshold || s.AsleepSeconds >= float64(cfg.MaxSleepS) {
					trig := machine.TrigEnergyLow
					if s.Energy.Deficit > cfg.WakeThreshold {
						trig = machine.TrigMaxSleep
					}
					s.Mode = modeNext(s.Mode, trig)
					s.AsleepSeconds = 0
					s.NextDreamS = 0
					emit(Wake{Cause: CauseScheduled})
				}
				// C-tier dreaming: deterministic sleep-time memory recombination on
				// an asleep-seconds cadence (0 disables). One Dreamed event per tick
				// at most; it references up to 3 Seen/journal hashes, never free text.
				if s.Mode == ModeAsleep && cfg.DreamEveryS > 0 &&
					(s.NextDreamS <= 0 || s.AsleepSeconds >= s.NextDreamS) {
					s.NextDreamS = s.AsleepSeconds + cfg.DreamEveryS
					if refs := dreamRefs(s); len(refs) > 0 {
						emit(Dreamed{Ts: e.Ts, Refs: refs})
					}
				}
			}

			if s.Mode == ModeAwake && !didMeaningful {
				// Freeze the idle target for this episode so behavior and forecast
				// agree (a per-tick jitter let the target move under the prediction).
				if s.IdleWindowS == 0 {
					s.IdleWindowS = idleAfterSeconds(s.OrganismID, s.TickCount, cfg.IdleAfterMinS, cfg.IdleAfterMaxS)
				}
				s.IdleTicks++
				s.IdleSeconds += dtSec
				// An async effect already in flight blocks a second deliberate
				// effect ("slow effect cannot wedge the tick": tick/sense/physiology
				// continue, but no overlapping action is launched).
				if s.ActiveEffectID == "" {
					// Action-loop policy/plan (ADR-059/060/061). Non-body actions
					// are decided on each quiet awake Tick exactly as live (one
					// Tick per batch), so full-log replay in one large batch
					// reproduces live state; body actions defer to the batch's
					// last-Tick habitat decision point (post-input state). The
					// PolicyDecision record is emitted before the action it
					// governs so the log reads cause-then-effect.
					skipDeliberate := false
					forceSelf := false
					if cfg.LLMEnabled && cfg.LLMActionLoop {
						planHandled := false
						if !localPlanSynced {
							if s.Plan != nil && ValidPlan(s.Plan) {
								localPlan = &localPlanView{
									id:          s.Plan.ID,
									thinkID:     s.Plan.ThinkID,
									goalID:      s.Plan.GoalID,
									steps:       cloneSlice(s.Plan.Steps),
									next:        s.Plan.Next,
									createdTick: s.Plan.CreatedTick,
									updatedTick: s.Plan.UpdatedTick,
								}
							} else {
								localPlan = nil
								pendingPlanBody = nil
							}
							localPlanSynced = true
						}
						if localPlan != nil {
							step := localPlan.steps[localPlan.next]
							stepNotice := IsNoticeIntent(step)
							ready := s.PendingNotice == "" || stepNotice
							if ready {
								if s.TickCount > localPlan.updatedTick && s.TickCount-localPlan.updatedTick > PlanMaxAgeTicks {
									emit(PlanCleared{ID: localPlan.id, Reason: PlanClearStale})
									if pendingPlanBody != nil && pendingPlanBody.planID == localPlan.id {
										pendingPlanBody = nil
									}
									localPlan = nil
								} else {
									out := s.evaluatePlanStep(cfg, step)
									dec := PolicyDecision{ThinkID: localPlan.thinkID, Proposal: step, PlanID: localPlan.id, StepIndex: localPlan.next, Tick: s.TickCount}
									planHandled = true
									if out.deferBody {
										if pendingPlanBody == nil || pendingPlanBody.planID != localPlan.id || pendingPlanBody.index != localPlan.next {
											pendingPlanBody = &planBodyRequest{planID: localPlan.id, thinkID: localPlan.thinkID, step: step, index: localPlan.next, tick: s.TickCount}
										}
										skipDeliberate = true
									} else if out.applied {
										dec.Applied = true
										dec.Action = step
										dec.Reason = PolicyReasonOK
										dec.Effect = out.effect
										emit(dec)
										if pendingPlanBody != nil && pendingPlanBody.planID == localPlan.id && pendingPlanBody.index == localPlan.next {
											pendingPlanBody = nil
										}
										localPlan.next++
										localPlan.updatedTick = s.TickCount
										if localPlan.next >= len(localPlan.steps) {
											localPlan = nil
										}
										switch {
										case IsNoticeIntent(step):
											req, hash, _, ok := s.takeNoticeEffect(cfg, e.Ts, step)
											if ok {
												effects = append(effects, *req)
												emit(*req)
												commitNotice(hash)
												s.LastAction = ActionNoticed
												meaningful = ActionNoticed
												didMeaningful = true
											}
										case step == LLMRecommendationSelf:
											forceSelf = true
										case step == LLMRecommendationRest:
											s.Mode = modeNext(s.Mode, machine.TrigRest)
											s.AsleepSeconds = 0
											s.SleepCount++
											s.NextDreamS = cfg.DreamEveryS
											s.LastAction = ActionSleep
											meaningful = ActionSleep
											didMeaningful = true
											emit(Slept{Energy: s.Energy.Deficit})
										case step == PolicyActionWait:
											skipDeliberate = true
										}
									} else {
										dec.Reason = out.reason
										emit(dec)
										if pendingPlanBody != nil && pendingPlanBody.planID == localPlan.id && pendingPlanBody.index == localPlan.next {
											pendingPlanBody = nil
										}
										localPlan = nil
									}
								}
							}
						}
						if !planHandled {
							if adv, ok := s.policyAdviceFor(cfg, policyConsumedLocal); ok {
								switch {
								case localPlan != nil:
									// A plan is already active (including paused on a
									// pending notice): consume new advice without
									// replacing it; deterministic policy may still
									// notice the pending item.
									dec := PolicyDecision{ThinkID: adv.id, Proposal: adv.proposal, Reason: PolicyReasonPlanActive}
									policyConsumedLocal = dec.ThinkID
									emit(dec)
								case len(adv.plan) > 0:
									dec, planSet, applied := s.evaluatePlanAdoption(cfg, adv, e.Ts)
									policyConsumedLocal = dec.ThinkID
									emit(dec)
									if applied && planSet != nil {
										planSet.CreatedTick = s.TickCount
										emit(*planSet)
										localPlan = &localPlanView{
											id:          planSet.ID,
											thinkID:     planSet.ThinkID,
											goalID:      planSet.GoalID,
											steps:       cloneSlice(planSet.Steps),
											next:        0,
											createdTick: s.TickCount,
											updatedTick: s.TickCount,
										}
										skipDeliberate = true
									}
								default:
									dec, deferBody, skip := s.evaluatePolicy(cfg, adv)
									switch {
									case skip:
										// forged/corrupt advice is inert
									case deferBody:
										policyBodyDeferred = true
										skipDeliberate = true
									default:
										policyConsumedLocal = dec.ThinkID
										emit(dec)
										if dec.Applied {
											switch {
											case IsNoticeIntent(dec.Action):
												req, hash, _, ok := s.takeNoticeEffect(cfg, e.Ts, dec.Action)
												if ok {
													effects = append(effects, *req)
													emit(*req)
													commitNotice(hash)
													s.LastAction = ActionNoticed
													meaningful = ActionNoticed
													didMeaningful = true
												}
											case dec.Action == PolicyActionWait:
												skipDeliberate = true
											case dec.Action == LLMRecommendationRest:
												s.Mode = modeNext(s.Mode, machine.TrigRest)
												s.AsleepSeconds = 0
												s.SleepCount++
												s.NextDreamS = cfg.DreamEveryS
												s.LastAction = ActionSleep
												meaningful = ActionSleep
												didMeaningful = true
												emit(Slept{Energy: s.Energy.Deficit})
											case dec.Action == LLMRecommendationSelf:
												forceSelf = true
											}
										}
									}
								}
							}
						}
					}
					if skipDeliberate {
						s.LastAction = ActionIdle
					} else if !didMeaningful {
						var act Action
						var req *EffectRequested
						if forceSelf && s.PendingNotice == "" {
							act, req = s.selfEffect(e.Ts)
						} else {
							act, req = s.deliberate(cfg, e.Ts)
						}
						s.LastAction = act
						if req != nil {
							effects = append(effects, *req)
							emit(*req)
							if act == ActionSelf {
								supersedeCommitment()
								emit(Committed{Action: ActionSelf, Target: "self", DeadlineS: s.AwakeSeconds + commitTimeoutSeconds(cfg)})
							}
							meaningful = act
							didMeaningful = true
						}
					}
				}
				// The body's habitat loop runs only on quiet awake ticks where no
				// deliberate cognitive action or in-flight effect is pending. A batch
				// emits at most one body action (from its last Tick), decided after all
				// input events have folded so an input HabitatAction later in the batch
				// cannot leave the decision stale; the action is inserted at the point
				// in emitted where the last Tick would have emitted it. The actual state
				// transition is folded from the emitted HabitatAction.
				if i == lastTickIdx && !habitatBroken && !didMeaningful && s.ActiveEffectID == "" && cfg.HabitatEnabled && s.Habitat != nil && habitat.Valid(*s.Habitat) {
					habitatDecisionIdx = len(emitted)
				}
			}

			// Prediction accountability: verify the outstanding forecast, then arm a
			// fresh one for what comes next. Resolved inline (the Tick is the
			// state-affecting event); PredictionChecked is a log-only record.
			for _, ev := range s.observePrediction(meaningful, didMeaningful, e.Ts, cfg) {
				emit(ev)
			}

			// Self-improvement: count meaningful actions and, at each window edge,
			// tune the organism's own novelty sensitivity to hold its tempo inside the
			// healthy band. Bounded by operator-set limits; every change is a logged
			// ParamTuned event (P8: growth is logged evolution, not self-rewrite).
			// Tuning only runs while awake: sleep time must not read as an idle
			// "tempo too low" window, and a halted organism must not keep rewriting
			// its own parameters.
			if didMeaningful && s.DegLevel < 3 {
				s.TuneActions++
			}
			if s.Mode == ModeAwake && s.DegLevel < 3 {
				for _, ev := range s.tuneTempo(cfg) {
					emit(ev)
				}
			}
			if cfg.LLMEnabled && s.Mode == ModeAwake && s.DegLevel < 3 && !timedOutThink &&
				len(effects) == 0 && !didMeaningful && s.ActiveEffectID == "" &&
				(s.LLM == nil || !s.LLM.Pending) {
				due := false
				if s.LLM == nil || s.LLM.NextDueAwakeS == 0 {
					due = s.AwakeSeconds >= cfg.LLMThinkEveryS
				} else {
					due = s.AwakeSeconds >= s.LLM.NextDueAwakeS
				}
				if due {
					nextDue := s.AwakeSeconds + cfg.LLMThinkEveryS
					if !math.IsNaN(nextDue) && !math.IsInf(nextDue, 0) {
						deadline := e.Ts + int64(cfg.LLMTimeoutMs)
						if deadline <= 0 || deadline < e.Ts {
							deadline = int64(cfg.LLMTimeoutMs)
						}
						emit(ThinkRequested{
							ID:            s.thinkID(e.Ts, "think"),
							RequestTick:   s.TickCount,
							DeadlineMs:    deadline,
							NextDueAwakeS: nextDue,
						})
					}
				}
			}

		case Wake:
			// Replay-stable record of the Asleep -> Awake edge (table no-op otherwise).
			s.Mode = modeNext(s.Mode, machine.TrigEnergyLow)

		case Slept:
			// Replay-stable: entering sleep is already applied on the Tick that
			// emitted this; folding the record itself must not double-count.
			s.Mode = modeNext(s.Mode, machine.TrigEnergyHigh)

		case Committed:
			// A voluntary commitment occupies the single slot (idempotent if the
			// same record is folded twice). A committed record emitted by a Tick
			// that is later halted/failed in the same input batch is logged after
			// the terminal event and must not reopen the slot while halted/sealed.
			if s.Mode == ModeHalt || s.Dead || !validCommitted(e) || s.CommitmentActive {
				break
			}
			s.CommitmentActive = true
			s.CommitmentAction = e.Action
			s.CommitmentTarget = e.Target
			s.CommitmentDeadlineS = e.DeadlineS
			commitmentResolved = false

		case CommitmentKept:
			if s.CommitmentActive && s.CommitmentAction == e.Action && s.CommitmentTarget == e.Target {
				s.CommitmentActive = false
				s.CommitmentAction = ActionIdle
				s.CommitmentTarget = ""
				s.CommitmentDeadlineS = 0
				s.CommitmentsKept++
				commitmentResolved = false
			}

		case CommitmentBroken:
			if s.CommitmentActive && s.CommitmentAction == e.Action && s.CommitmentTarget == e.Target {
				s.CommitmentActive = false
				s.CommitmentAction = ActionIdle
				s.CommitmentTarget = ""
				s.CommitmentDeadlineS = 0
				s.CommitmentsBroken++
				commitmentResolved = false
			}

		case GoalSet:
			if e.Provenance != ProvenanceOperator || !ValidOperatorID(e.ID) || !ValidGoalText(e.Text) ||
				(e.Mutability != GoalMutabilityFixed && e.Mutability != GoalMutabilityAdjustable) {
				break // operator-only goal writes; invalid/corrupt records are state no-ops
			}
			ensureClone()
			g := Goal{ID: e.ID, Text: e.Text, Provenance: e.Provenance, Mutability: e.Mutability, Ts: e.Ts}
			replaced := false
			for i := range s.Goals {
				if s.Goals[i].ID == g.ID {
					s.Goals[i] = g
					replaced = true
					break
				}
			}
			if !replaced {
				if len(s.Goals) >= GoalCap {
					n := len(s.Goals)
					copy(s.Goals, s.Goals[n-GoalCap+1:])
					s.Goals[GoalCap-1] = g
					s.Goals = s.Goals[:GoalCap]
				} else {
					s.Goals = append(s.Goals, g)
				}
			}

		case GoalRetired:
			// Empty provenance is accepted for legacy records; non-operator
			// provenance is rejected like GoalSet.
			if (e.Provenance != "" && e.Provenance != ProvenanceOperator) || !ValidOperatorID(e.ID) {
				break
			}
			for i := range s.Goals {
				if s.Goals[i].ID == e.ID {
					ensureClone()
					s.Goals = append(s.Goals[:i], s.Goals[i+1:]...)
					break
				}
			}
			clearedGoalPlan := ""
			if s.Plan != nil && s.Plan.GoalID == e.ID {
				planID := s.Plan.ID
				clearedGoalPlan = planID
				ensureClone()
				s.Plan = nil
				localPlanSynced = false
				emit(PlanCleared{ID: planID, Reason: PlanClearGoalRetired})
			}
			if localPlan != nil && localPlan.goalID == e.ID {
				if localPlan.id != clearedGoalPlan {
					emit(PlanCleared{ID: localPlan.id, Reason: PlanClearGoalRetired})
				}
				if pendingPlanBody != nil && pendingPlanBody.planID == localPlan.id {
					pendingPlanBody = nil
				}
				localPlan = nil
				localPlanSynced = false
			}

		case Remembered:
			if e.Provenance != ProvenanceOperator || !ValidOperatorID(e.ID) || !ValidMemoryText(e.Text) {
				break // operator-only memory writes; non-operator/corrupt records are no-ops
			}
			ensureClone()
			m := Memory{ID: e.ID, Text: e.Text, Provenance: e.Provenance, Ts: e.Ts}
			replaced := false
			for i := range s.Memories {
				if s.Memories[i].ID == m.ID {
					s.Memories[i] = m
					replaced = true
					break
				}
			}
			if !replaced {
				if len(s.Memories) >= MemoryCap {
					n := len(s.Memories)
					copy(s.Memories, s.Memories[n-MemoryCap+1:])
					s.Memories[MemoryCap-1] = m
					s.Memories = s.Memories[:MemoryCap]
				} else {
					s.Memories = append(s.Memories, m)
				}
			}

		case Forgotten:
			if (e.Provenance != "" && e.Provenance != ProvenanceOperator) || !ValidOperatorID(e.ID) {
				break
			}
			for i := range s.Memories {
				if s.Memories[i].ID == e.ID {
					ensureClone()
					s.Memories = append(s.Memories[:i], s.Memories[i+1:]...)
					break
				}
			}

		case Dreamed:
			var refs []Ref
			for _, ref := range e.Refs {
				if ref.Hash == "" {
					continue
				}
				refs = append(refs, ref)
				if len(refs) == 3 {
					break
				}
			}
			if len(refs) == 0 {
				break // empty/phantom dream is a state no-op
			}
			ensureClone()
			s.Dreams++
			s.LastDreamRefs = append([]Ref(nil), refs...)

		case HabitatAction:
			if !cfg.HabitatEnabled || s.Dead || s.Mode != ModeAwake || s.Habitat == nil ||
				!habitat.ValidAction(e.Action) || !habitat.Valid(*s.Habitat) {
				break
			}
			next := habitat.Apply(*s.Habitat, e.Action)
			if next == *s.Habitat {
				break
			}
			s.Habitat = &next

		case ParamTuned:
			// Replay-stable: the tuning itself was applied inline on the Tick that
			// emitted this; folding the record sets the same value (idempotent).
			// Clamp to the operator bounds: a corrupt/foreign record must not widen
			// the organism's own governance (P8). Only the closed v1 parameter
			// allowlist (notice_thr) is applied; unknown params are safe no-ops.
			if e.Param == "notice_thr" {
				v := e.To
				if math.IsNaN(v) || math.IsInf(v, 0) {
					break
				}
				if v < cfg.NoticeThrMin {
					v = cfg.NoticeThrMin
				}
				if v > cfg.NoticeThrMax {
					v = cfg.NoticeThrMax
				}
				s.NoticeThr = v
				s.ThrLearned = true
			}

		case Resume:
			// Resume leaves Halt only: a sealed (Dead) organism is terminal and can
			// never be revived by a resume event. The table has no Awake/Asleep
			// resume row, so modeNext keeps the mode there. It also lowers the
			// degradation ladder only when leaving Halt so a resumed organism starts
			// healthy (a rung-4 halt cannot be bypassed by leaving DegLevel at 4),
			// and drops any stale in-flight effect id from the abandoned halt epoch.
			if !s.Dead {
				if s.Mode == ModeHalt {
					s.DegLevel = 0
					s.ActiveEffectID = ""
				}
				s.Mode = modeNext(s.Mode, machine.TrigResume)
			}

		case Halted:
			halt("halt")

		case Briefing:
			s.Briefings++

		case ResumeNote:
			s.ResumeNotes++

		case Dead:
			halt("dead")
			s.Dead = true

		case ClockJump:
			s.ClockJumpCount++

		case LogTruncated:
			s.LogTruncations++

		case SegmentArchived:
			s.ArchivedSegments++

		case BudgetTrip:
			s.BudgetTrips++

		case Degraded:
			// Fold is monotone: Degraded only raises the rung, so a duplicate or
			// out-of-order record can never regress the ladder.
			lvl := e.Level
			if lvl > 4 {
				lvl = 4
			}
			if lvl > s.DegLevel {
				s.DegLevel = lvl
			}
			s.DegradedCount++
			if s.DegLevel >= 4 {
				halt("degraded")
			}

		case Recovered:
			// Recovered only lowers the rung (clamped to 0..4); a stray record from
			// a healthy state must not raise DegLevel.
			lvl := e.Level
			if lvl > 4 {
				lvl = 4
			}
			if lvl < s.DegLevel {
				s.DegLevel = lvl
			}
			s.RecoveredCount++

		case ThinkRequested:
			if !validThinkRequested(e) {
				break
			}
			llm := ensureLLM()
			if llm.Pending {
				llm.Ignored++
				break
			}
			llm.Pending = true
			llm.PendingID = e.ID
			llm.PendingTick = e.RequestTick
			llm.DeadlineMs = e.DeadlineMs
			llm.NextDueAwakeS = e.NextDueAwakeS
			llm.Requests++

		case ThinkCompleted:
			if !validThinkCompleted(e) {
				break
			}
			llm := ensureLLM()
			if llm.Pending && llm.PendingID == e.ID {
				reqTick := llm.PendingTick
				llm.Pending = false
				llm.PendingID = ""
				llm.PendingTick = 0
				llm.DeadlineMs = 0
				llm.Completed++
				llm.LastRecommendation = e.Recommendation
				llm.LastConfidence = e.Confidence
				llm.LastReason = e.Reason
				llm.LastModel = e.Model
				llm.LastPromptSHA256 = e.PromptSHA256
				llm.LastInputTokens = e.InputTokens
				llm.LastOutputTokens = e.OutputTokens
				llm.LastDurationMs = e.DurationMs
				llm.LastRequestTick = reqTick
				llm.LastResultTick = s.TickCount
				llm.LastThinkID = e.ID
				llm.LastPlan = cloneSlice(e.Plan)
				llm.LastGoalID = e.GoalID
			} else {
				llm.Ignored++
			}

		case ThinkFailed:
			if !validThinkFailed(e) {
				break
			}
			llm := ensureLLM()
			if llm.Pending && llm.PendingID == e.ID {
				llm.Pending = false
				llm.PendingID = ""
				llm.PendingTick = 0
				llm.DeadlineMs = 0
				llm.Failed++
			} else {
				llm.Ignored++
			}

		case PolicyDecision:
			// Authoritative fold of one policy outcome. Regular decisions consume
			// the matching last think id once; plan-step decisions (PlanID set)
			// validate against the active plan and advance or clear it, so
			// full-log replay is independent of batch boundaries. Invalid fields,
			// foreign ids/steps, or duplicate decisions are state no-ops.
			if !validPolicyDecision(e) || s.LLM == nil {
				break
			}
			if e.PlanID != "" {
				if s.Plan == nil || !ValidPlan(s.Plan) || s.Plan.ID != e.PlanID || s.Plan.Next != e.StepIndex ||
					s.Plan.ThinkID != e.ThinkID || s.Plan.Steps[s.Plan.Next] != e.Proposal {
					break
				}
				ensureClone()
				llm := s.LLM
				// Never rewind consumption past a newer think consumed while the
				// plan was paused (e.g. a plan_active rejection); only claim the
				// plan's own think when nothing newer is already consumed.
				if llm.PolicyConsumedID == "" || llm.PolicyConsumedID == s.Plan.ThinkID {
					llm.PolicyConsumedID = s.Plan.ThinkID
				}
				llm.LastPolicyProposal = e.Proposal
				llm.LastPolicyAction = e.Action
				llm.LastPolicyReason = e.Reason
				llm.LastPolicyEffect = e.Effect
				if e.Applied {
					llm.PolicyApplied++
					s.Plan.Next++
					// Use the emitting Tick's stamp when present; records without a
					// stamp leave UpdatedTick unchanged so fold-time TickCount (which
					// depends on batch boundaries) never shifts plan staleness.
					upd := e.Tick
					if upd == 0 {
						upd = s.Plan.UpdatedTick
					}
					if upd < s.Plan.CreatedTick {
						upd = s.Plan.CreatedTick
					}
					if upd < s.Plan.UpdatedTick {
						upd = s.Plan.UpdatedTick
					}
					s.Plan.UpdatedTick = upd
					if s.Plan.Next >= len(s.Plan.Steps) {
						s.Plan = nil
					}
				} else {
					llm.PolicyRejected++
					s.Plan = nil
				}
				localPlanSynced = false
				break
			}
			if s.LLM.LastThinkID != e.ThinkID || s.LLM.PolicyConsumedID == e.ThinkID {
				break
			}
			llm := ensureLLM()
			llm.PolicyConsumedID = e.ThinkID
			llm.LastPolicyProposal = e.Proposal
			llm.LastPolicyAction = e.Action
			llm.LastPolicyReason = e.Reason
			llm.LastPolicyEffect = e.Effect
			if e.Applied {
				llm.PolicyApplied++
			} else {
				llm.PolicyRejected++
			}

		case PlanSet:
			// Adopt a bounded plan corresponding to the current accepted think
			// result when no plan is already active. Invalid/foreign records are
			// state no-ops.
			if !ValidPlanID(e.ID) || !ValidThinkID(e.ThinkID) ||
				(e.GoalID != "" && !ValidOperatorID(e.GoalID)) {
				break
			}
			if len(e.Steps) == 0 || len(e.Steps) > PlanMaxSteps {
				break
			}
			validSteps := true
			for _, step := range e.Steps {
				if !ValidPlanStep(step) {
					validSteps = false
					break
				}
			}
			if !validSteps || s.LLM == nil || s.LLM.LastThinkID != e.ThinkID || s.Plan != nil || s.TickCount == 0 {
				// Plans are adopted by a policy Tick (TickCount >= 1); a PlanSet
				// folded before any Tick is out-of-order/forged and ignored.
				break
			}
			// Adopt only when the applied plan-adoption decision for this think
			// has folded and the payload matches the accepted completion: a
			// forged PlanSet cannot install arbitrary steps/goal under a real
			// think id.
			if s.LLM.PolicyConsumedID != e.ThinkID || s.LLM.LastPolicyAction != PolicyActionPlan ||
				s.LLM.LastPolicyReason != PolicyReasonOK || e.GoalID != s.LLM.LastGoalID ||
				!equalPlanSteps(e.Steps, s.LLM.LastPlan) {
				break
			}
			if e.GoalID != "" {
				goalFound := false
				for _, g := range s.Goals {
					if g.ID == e.GoalID {
						goalFound = true
						break
					}
				}
				if !goalFound {
					// The bound goal was retired (e.g. in this same batch) or never
					// existed; a plan must not outlive its goal.
					break
				}
			}
			// A plan cannot be adopted by an organism that halted or died in the
			// same batch (the emitted PlanSet is logged after the halt and must
			// not resurrect a plan on Resume).
			if s.Mode == ModeHalt || s.Dead {
				break
			}
			if e.CreatedTick == 0 || e.CreatedTick > s.TickCount {
				// Adopting ticks stamp CreatedTick; a stamp in the future or absent
				// is forged/out-of-order.
				break
			}
			ensureClone()
			s.Plan = &Plan{
				ID:          e.ID,
				ThinkID:     e.ThinkID,
				GoalID:      e.GoalID,
				Steps:       cloneSlice(e.Steps),
				Next:        0,
				CreatedTick: e.CreatedTick,
				UpdatedTick: e.CreatedTick,
			}
			localPlanSynced = false

		case PlanCleared:
			if !ValidPlanID(e.ID) || !ValidPlanClearReason(e.Reason) {
				break
			}
			if s.Plan != nil && s.Plan.ID == e.ID {
				ensureClone()
				s.Plan = nil
				localPlanSynced = false
			}
			if localPlan != nil && localPlan.id == e.ID {
				if pendingPlanBody != nil && pendingPlanBody.planID == e.ID {
					pendingPlanBody = nil
				}
				localPlan = nil
				localPlanSynced = false
			}

		case ThinkTimedOut:
			if !ValidThinkID(e.ID) {
				break
			}
			llm := ensureLLM()
			if llm.Pending && llm.PendingID == e.ID {
				llm.Pending = false
				llm.PendingID = ""
				llm.PendingTick = 0
				llm.DeadlineMs = 0
				llm.Timeouts++
			} else {
				llm.Ignored++
			}
		}
		// Fold the event through the hierarchical life-stage machine after the
		// flat state transition, then reconcile Mode/Dead consistency. Log-only
		// events are state no-ops and must not mutate Stage either.
		if !isLogOnlyKind(ev.Kind()) {
			s.advanceStage(ev.Kind())
		}
	}
	// A batch that ends without a Tick but carries a Perceived event (e.g. a
	// lone Perceived event) still resolves its topItem candidate immediately.
	// A batch WITH a Tick already resolved ambient candidates at the Tick, so
	// this pass only surfaces any candidates left unresolved by a skipped Tick
	// (e.g. a halted batch) as NovelIgnored and never promotes a second queued
	// task (that would emit an orphan Committed the single-slot fold drops and
	// mismatch PendingNotice against the in-flight commitment). An emitted-only
	// fold (Session.Preview's second Reduce over emitted records) has neither a
	// Tick nor a Perceived event and must not start new notices either;
	// remaining queued tasks are promoted by the next Tick's normal path after
	// the effect completes.
	applyTopNotice(lastTickIdx < 0 && sawPerceived)
	// Decide the last Tick's single body action from the batch's final post-input
	// state so input HabitatAction records processed after that Tick are respected.
	// A deferred body-action policy proposal is applied or rejected here against
	// that same post-input state, with its PolicyDecision inserted before the
	// governed HabitatAction.
	if habitatDecisionIdx >= 0 && s.Mode == ModeAwake && !s.Dead && s.ActiveEffectID == "" &&
		cfg.HabitatEnabled && s.Habitat != nil && habitat.Valid(*s.Habitat) {
		bodyDecisionRan = true
		action := habitat.ActionIdle
		if pendingPlanBody != nil {
			// Only apply the deferred step while its plan is still active (a
			// GoalRetired/Halt/clear in the same batch must not let the stale body
			// decision execute after the plan is gone).
			planMatches := (s.Plan != nil && s.Plan.ID == pendingPlanBody.planID) ||
				(localPlan != nil && localPlan.id == pendingPlanBody.planID)
			if planMatches {
				dec := PolicyDecision{ThinkID: pendingPlanBody.thinkID, Proposal: pendingPlanBody.step, PlanID: pendingPlanBody.planID, StepIndex: pendingPlanBody.index, Tick: pendingPlanBody.tick}
				if ha, aok := bodyActionFor(pendingPlanBody.step); aok && legalBodyAction(*s.Habitat, pendingPlanBody.step) {
					action = ha
					dec.Applied = true
					dec.Action = pendingPlanBody.step
					dec.Reason = PolicyReasonOK
				} else {
					dec.Reason = PolicyReasonIllegalAction
				}
				insertEmitted(habitatDecisionIdx, dec)
				habitatDecisionIdx++
			}
			pendingPlanBody = nil
		}
		if action == habitat.ActionIdle && policyBodyDeferred {
			if adv, ok := s.policyAdviceFor(cfg, policyConsumedLocal); ok && IsBodyRecommendation(adv.proposal) {
				dec := PolicyDecision{ThinkID: adv.id, Proposal: adv.proposal}
				proposed := habitat.ActionIdle
				if ha, aok := bodyActionFor(adv.proposal); aok && legalBodyAction(*s.Habitat, adv.proposal) {
					proposed = ha
					dec.Applied = true
					dec.Action = adv.proposal
					dec.Reason = PolicyReasonOK
				} else {
					dec.Reason = PolicyReasonIllegalAction
				}
				policyConsumedLocal = dec.ThinkID
				insertEmitted(habitatDecisionIdx, dec)
				habitatDecisionIdx++
				action = proposed
			}
		}
		if action == habitat.ActionIdle {
			action = habitat.Decide(*s.Habitat)
		}
		if action != habitat.ActionIdle {
			insertEmitted(habitatDecisionIdx, HabitatAction{Action: action})
		}
	}
	if pendingPlanBody != nil && !bodyDecisionRan {
		// The deferred plan body step could not reach the habitat decision point
		// (e.g. the organism halted/dead, an effect became active, or the habitat
		// was broken in this batch). Consume it visibly so the plan clears.
		planMatches := (s.Plan != nil && s.Plan.ID == pendingPlanBody.planID) ||
			(localPlan != nil && localPlan.id == pendingPlanBody.planID)
		if planMatches {
			reason := PolicyReasonIllegalAction
			if s.Mode != ModeAwake || s.Dead || s.ActiveEffectID != "" {
				reason = PolicyReasonBusy
			}
			emit(PolicyDecision{ThinkID: pendingPlanBody.thinkID, Proposal: pendingPlanBody.step, PlanID: pendingPlanBody.planID, StepIndex: pendingPlanBody.index, Tick: pendingPlanBody.tick, Reason: reason})
		}
		pendingPlanBody = nil
	}
	if policyBodyDeferred && !bodyDecisionRan {
		// The deferred body proposal could not reach the habitat decision point
		// (e.g. the organism halted/dead, an effect became active, or the
		// habitat was broken in this batch). Consume it visibly and fall back.
		if adv, ok := s.policyAdviceFor(cfg, policyConsumedLocal); ok && IsBodyRecommendation(adv.proposal) {
			reason := PolicyReasonIllegalAction
			if s.Mode != ModeAwake || s.Dead || s.ActiveEffectID != "" {
				reason = PolicyReasonBusy
			}
			dec := PolicyDecision{ThinkID: adv.id, Proposal: adv.proposal, Reason: reason}
			policyConsumedLocal = dec.ThinkID
			emit(dec)
		}
	}
	emitted = filterHabitatEmissions(cfg, s, emitted)
	return s, emitted, effects
}

// filterHabitatEmissions drops habitat actions that the emitted-fold pass
// (Preview/replay) would reject, e.g. an action emitted by an early Tick in a
// multi-tick batch whose final state is asleep/halted/dead. The returned list
// therefore contains only actions the emitted state transition can absorb.
func filterHabitatEmissions(cfg config.Config, st State, emitted []Event) []Event {
	if len(emitted) == 0 {
		return emitted
	}
	hasHabitat := false
	for _, ev := range emitted {
		if _, ok := ev.(HabitatAction); ok {
			hasHabitat = true
			break
		}
	}
	if !hasHabitat {
		return emitted
	}
	pass := func(collect bool) ([]Event, bool) {
		mode, dead := st.Mode, st.Dead
		cur := habitat.New()
		hasState := st.Habitat != nil
		if hasState {
			cur = *st.Habitat
		}
		dropped := false
		var kept []Event
		if collect {
			kept = make([]Event, 0, len(emitted))
		}
		for _, ev := range emitted {
			keep := true
			switch e := ev.(type) {
			case Slept:
				mode = modeNext(mode, machine.TrigEnergyHigh)
			case Wake:
				mode = modeNext(mode, machine.TrigEnergyLow)
			case Halted:
				mode = modeNext(mode, machine.TrigHalt)
			case Dead:
				dead = true
				mode = modeNext(mode, machine.TrigHalt)
			case Degraded:
				if e.Level >= 4 {
					dead = true
					mode = modeNext(mode, machine.TrigHalt)
				}
			case Resume:
				mode = modeNext(mode, machine.TrigResume)
			case HabitatAction:
				if !cfg.HabitatEnabled || dead || mode != ModeAwake || !hasState ||
					!habitat.ValidAction(e.Action) || !habitat.Valid(cur) {
					keep = false
				} else if next := habitat.Apply(cur, e.Action); next == cur {
					keep = false
				} else {
					cur = next
				}
			}
			if !keep {
				dropped = true
				continue
			}
			if collect {
				kept = append(kept, ev)
			}
		}
		return kept, dropped
	}
	if _, dropped := pass(false); !dropped {
		return emitted
	}
	kept, _ := pass(true)
	return kept
}

// observePrediction resolves the outstanding forecast against what actually
// happened (or a timeout), then arms a fresh forecast for the next meaningful
// action. It mutates prediction state inline and returns LOG-ONLY
// PredictionChecked records; those records never change state when folded.
// enterHalt centralizes halt side effects so every terminal path (Halted record,
// live failed effect, rung-4 degradation) leaves identical state: Halt mode and
// no stale pending forecast (an operator halt is not a missed prediction).
func (s *State) enterHalt() {
	s.Mode = modeNext(s.Mode, machine.TrigHalt)
	s.PredPending = false
	if s.LLM != nil && s.LLM.Pending {
		s.LLM.Pending = false
		s.LLM.PendingID = ""
		s.LLM.PendingTick = 0
		s.LLM.DeadlineMs = 0
	}
	// A halted organism abandons any undelivered notice and any active plan;
	// Resume must start clean.
	s.PendingNotice = ""
	s.PendingFrom = ""
	s.PendingSource = ""
	s.Plan = nil
}

func (s *State) observePrediction(actual Action, did bool, nowMs int64, cfg config.Config) []Event {
	var out []Event
	if s.PredPending {
		if did {
			matched := actual == s.PredAction
			if matched {
				s.PredHits++
			} else {
				s.PredMisses++
			}
			out = append(out, PredictionChecked{Matched: matched, Predicted: s.PredAction, Actual: actual, Reason: "action"})
			s.PredPending = false
		} else if nowMs > s.PredDeadlineMs {
			// Resolve the timeout regardless of mode: a forecast must not stay
			// pending through sleep and fire a spurious miss on the first awake tick.
			s.PredMisses++
			out = append(out, PredictionChecked{Matched: false, Predicted: s.PredAction, Actual: ActionIdle, Reason: "timeout"})
			s.PredPending = false
		}
	}
	// Arm a fresh forecast only on a settled tick: never on a tick that just did a
	// meaningful action, because its EffectDone arrives on the NEXT event and resets
	// the idle clock — arming now would orphan the forecast (it would time out). This
	// was the source of spurious "predicted self, stayed idle" timeouts.
	if s.Mode == ModeAwake && !s.PredPending && !did && s.DegLevel < 3 && s.ActiveEffectID == "" {
		p := PredictNext(cfg, *s)
		eta := p.ETASeconds
		if math.IsNaN(eta) || eta < 0 || eta >= 1e9 {
			eta = 3600
		}
		s.PredAction = p.Action
		// Generous grace: the forecast is about WHICH action comes next, not a split
		// second. A timeout means genuinely stuck, not a few seconds late.
		s.PredDeadlineMs = nowMs + int64(eta*1000) + 60_000
		s.PredPending = true
	}
	return out
}

func (s *State) deliberate(cfg config.Config, nowMs int64) (Action, *EffectRequested) {
	if s.PendingNotice != "" {
		hash := s.PendingNotice
		from := s.PendingFrom
		source := s.PendingSource
		s.PendingNotice = ""
		s.PendingFrom = ""
		s.PendingSource = ""
		s.LastNovelTsMs = nowMs
		if WorldSourceEnabled(source, cfg) {
			// Addressed world task: emit the closed world-request effect for the
			// adapter's request channel. The task envelope itself is untrusted;
			// only its content hash identifies it.
			return ActionNoticed, &EffectRequested{ID: s.effectID(nowMs, "world:"+hash), Type: WorldEffectRequest, KindName: "noticed", TaskHash: hash, Delivery: WorldSourceDelivery(source)}
		}
		if from != "" {
			return ActionNoticed, &EffectRequested{ID: s.effectID(nowMs, "reply:"+hash), Type: "write-message", KindName: "reply", To: from}
		}
		return ActionNoticed, &EffectRequested{ID: s.effectID(nowMs, hash), Type: "write-journal", KindName: "noticed"}
	}
	if s.idlePastWindow(cfg) {
		return s.selfEffect(nowMs)
	}
	return ActionIdle, nil
}

// selfEffect returns the deterministic self-journal deliberation result. It is
// shared by the idle-window path and an applied policy "self" proposal.
func (s *State) selfEffect(nowMs int64) (Action, *EffectRequested) {
	return ActionSelf, &EffectRequested{ID: s.effectID(nowMs, "self"), Type: "write-journal", KindName: "self"}
}

func (s *State) idlePastWindow(cfg config.Config) bool {
	return s.IdleSeconds >= IdleWindowFor(cfg, *s)
}

// IdleWindowFor returns the frozen idle window for the current episode, or the
// deterministic per-tick target when no episode has frozen one yet. Shared by
// the reducer and the think prompt so idle_window_elapsed agrees with the
// reducer's self-journal trigger.
func IdleWindowFor(cfg config.Config, s State) float64 {
	if s.IdleWindowS != 0 {
		return s.IdleWindowS
	}
	return idleAfterSeconds(s.OrganismID, s.TickCount, cfg.IdleAfterMinS, cfg.IdleAfterMaxS)
}

// EffectiveNoticeThr is the organism's current novelty sensitivity: the learned
// value once it has tuned (ThrLearned), else the operator default. Shared by self,
// narrative and the reducer so there is one source of truth.
func EffectiveNoticeThr(cfg config.Config, s State) float64 {
	if s.ThrLearned {
		return s.NoticeThr
	}
	return cfg.NoticeThr
}

func (s *State) noticeThreshold(cfg config.Config) float64 {
	return EffectiveNoticeThr(cfg, *s)
}

// tuneTempo is the self-improvement rule: at each window edge it measures its own
// meaningful-action rate (over AWAKE time, see TuneWinS). Too high -> become more
// selective (raise noticeThr); too low -> become more attentive (lower it).
// Clamped to the operator bounds in config, so the organism can tune itself but
// never widen its own limits.
func (s *State) tuneTempo(cfg config.Config) []Event {
	if cfg.TuneWindowS <= 0 {
		return nil
	}
	since := s.AwakeSeconds - s.TuneWinStartS
	if since < cfg.TuneWindowS {
		return nil
	}
	hours := since / 3600.0
	rate := 0.0
	if hours > 0 {
		rate = float64(s.TuneActions) / hours
	}
	acts := s.TuneActions
	thr := s.noticeThreshold(cfg)
	newThr := thr
	reason := ""
	switch {
	case rate > cfg.TuneHighPerH:
		newThr = thr + cfg.TuneLR
		reason = "tempo-high"
	case rate < cfg.TuneLowPerH:
		newThr = thr - cfg.TuneLR
		reason = "tempo-low"
	}
	clamped := false
	if newThr < cfg.NoticeThrMin {
		if newThr != cfg.NoticeThrMin {
			clamped = true
		}
		newThr = cfg.NoticeThrMin
	}
	if newThr > cfg.NoticeThrMax {
		if newThr != cfg.NoticeThrMax {
			clamped = true
		}
		newThr = cfg.NoticeThrMax
	}
	s.TuneWinStartS = s.AwakeSeconds
	s.TuneActions = 0
	if newThr == thr {
		return nil
	}
	s.NoticeThr = newThr
	s.ThrLearned = true
	s.TunedCount++
	return []Event{ParamTuned{
		Param: "notice_thr", From: thr, To: newThr, Reason: reason,
		RatePerH: rate, Actions: acts, WindowS: since, Clamped: clamped,
	}}
}

func (s *State) effectID(nowMs int64, salt string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|%d|%s", s.OrganismID, s.TickCount, nowMs, salt)
	return fmt.Sprintf("e-%x", h.Sum(nil)[:8])
}

func (s *State) thinkID(nowMs int64, salt string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|think|%d|%d|%s", s.OrganismID, s.TickCount, nowMs, salt)
	return fmt.Sprintf("t-%x", h.Sum(nil)[:8])
}

func (s *State) planID(nowMs int64, thinkID string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|plan|%d|%d|%s", s.OrganismID, s.TickCount, nowMs, thinkID)
	return fmt.Sprintf("p-%x", h.Sum(nil)[:8])
}

// dreamRefs picks up to three memories for a dream episode: the most recent
// journal refs first, then recent Seen hashes (most-recent-first, deduplicated
// by hash). Hashes only — no preview or free text can enter a dream record.
func dreamRefs(s State) []Ref {
	out := make([]Ref, 0, 3)
	seen := map[string]bool{}
	for i := len(s.JournalRefs) - 1; i >= 0 && len(out) < 3; i-- {
		r := s.JournalRefs[i]
		if r.Hash == "" || seen[r.Hash] {
			continue
		}
		seen[r.Hash] = true
		out = append(out, r)
	}
	for i := len(s.SeenOrder) - 1; i >= 0 && len(out) < 3; i-- {
		h := s.SeenOrder[i]
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, Ref{Hash: h, Seq: s.Seen[h]})
	}
	return out
}

func commitTimeoutSeconds(cfg config.Config) float64 {
	t := 2 * float64(cfg.IdleAfterMaxS)
	if t <= 0 {
		t = 300
	}
	return t
}

func idleAfterSeconds(orgID string, tickCount uint64, minS, maxS int64) float64 {
	if maxS < minS {
		maxS = minS
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], tickCount)
	h := sha256.New()
	h.Write([]byte(orgID))
	h.Write(b[:])
	sum := h.Sum(nil)
	n := binary.BigEndian.Uint32(sum[:4])
	span := uint32(maxS - minS + 1)
	if span == 0 {
		return float64(minS)
	}
	return float64(minS) + float64(n%span)
}
