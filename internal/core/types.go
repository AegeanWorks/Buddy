package core

import "buddy/internal/habitat"

type Mode uint8

const (
	ModeAwake Mode = iota
	ModeAsleep
	ModeHalt
)

type Cause uint8

const (
	CauseScheduled Cause = iota
	CauseOperator
)

type HaltReason uint8

const (
	HaltVeto HaltReason = iota
	HaltCaps
	HaltBudget
	HaltAppend
	HaltCorruption
	HaltKillSwitch
	HaltCtxDone
	HaltSignal
	// HaltPerceive: the sensing surface is unusable (inbox missing or linked):
	// fail closed rather than ticking blind with self-journals.
	HaltPerceive
	// HaltEffects: the reducer proposed more effects in one tick than
	// maxReqsPerTick allows (a request-throughput cap, not input HaltCaps).
	HaltEffects
	// HaltUnknown: an effect was started but its outcome could not be verified
	// (async/reserve-lease reconciliation); surfaced, never guessed.
	HaltUnknown
)

// DeliveryClass names how an EffectRequested is delivered. InlineTrusted is the
// v1 serial write-journal path; Async uses EffectStarted/OutcomeUnknown and
// reserve-lease reconciliation; Egress is reserved for external effects (closed
// and rejected until the egress redaction boundary exists).
type DeliveryClass uint8

const (
	DeliveryInlineTrusted DeliveryClass = iota
	DeliveryAsync
	DeliveryEgress
)

// EffectReasonOrphaned marks an EffectDone synthesized by boot reconciliation for
// a planned effect whose artifact is missing. Every failed EffectDone, including
// an orphaned one, is terminal on replay (a torn Halted tail must not leave an
// organism awake after a missing artifact).
const EffectReasonOrphaned = "orphaned"

// Action is the outcome of one deliberation step.
type Action uint8

const (
	ActionIdle Action = iota
	ActionNoticed
	ActionSelf
	ActionSleep
)

type Drive struct {
	Deficit float64 `json:"deficit"`
}

// Goal is a persistent, operator-set intention (plan §4 goals {text,
// provenance, mutability}). Goals live in folded state (survive replay and
// snapshots) and cannot be created from perceived content (closed effect
// boundary: only the operator CLI appends GoalSet/GoalRetired).
type Goal struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	Provenance string `json:"provenance"`
	Mutability string `json:"mutability"`
	Ts         int64  `json:"ts,omitempty"`
}

const (
	GoalMutabilityFixed      = "fixed"
	GoalMutabilityAdjustable = "adjustable"
	ProvenanceOperator       = "operator"
	GoalCap                  = 16
)

type Ref struct {
	Hash string `json:"hash"`
	Seq  uint64 `json:"seq"`
}

type State struct {
	Mode      Mode  `json:"mode"`
	Energy    Drive `json:"energy"`
	Curiosity Drive `json:"curiosity"`

	LastNoticed   string `json:"last_noticed"`
	LastNovelTsMs int64  `json:"last_novel_ts_ms"`
	PendingNotice string `json:"pending_notice"`
	// PendingFrom is the social peer id for a pending notice from Source=="social"
	// (empty for inbox items); it selects write-message when deliberated.
	PendingFrom string `json:"pending_from,omitempty"`
	// PendingSource is the perceived channel ("workspace") for a pending notice
	// that must produce an adapter effect (world-request) when deliberated;
	// empty for ordinary inbox/social notices.
	PendingSource string `json:"pending_source,omitempty"`

	Seen      map[string]uint64 `json:"seen"`
	SeenOrder []string          `json:"seen_order"`

	JournalRefs []Ref `json:"journal_refs"`

	// JournalCount is the total successful journal effects (JournalRefs is capped).
	JournalCount uint64 `json:"journal_count"`

	// Bounded dedupe of applied EffectDone ids (idempotent EffectDone).
	AppliedIDs   map[string]bool `json:"applied_ids"`
	AppliedOrder []string        `json:"applied_order"`

	TickCount     uint64  `json:"tick_count"`
	IdleTicks     int     `json:"idle_ticks"`
	IdleSeconds   float64 `json:"idle_seconds"`  // real elapsed quiet time (dt-based), cadence-independent
	IdleWindowS   float64 `json:"idle_window_s"` // frozen target for this idle episode (stable, not re-jittered)
	LivedSeconds  float64 `json:"lived_seconds"` // real elapsed lifetime (dt-based)
	AwakeSeconds  float64 `json:"awake_seconds"` // awake-only time (for tempo tuning)
	AsleepSeconds float64 `json:"asleep_seconds"`
	LastAction    Action  `json:"last_action"`

	// Self-tuning: learned sensitivity (used only when ThrLearned; a 0.0 value is
	// legal when NoticeThrMin is 0, so no numeric sentinel) and the tuning window.
	NoticeThr     float64 `json:"notice_thr"`
	ThrLearned    bool    `json:"thr_learned"`
	TuneWinStartS float64 `json:"tune_win_start_s"`
	TuneActions   int     `json:"tune_actions"`
	TunedCount    uint64  `json:"tuned_count"`

	OrganismID   string `json:"organism_id"`
	SoftIdentity string `json:"soft_identity"`

	NovelIgnoredCount uint64 `json:"novel_ignored_count"`
	ClockJumpCount    uint64 `json:"clock_jump_count"`
	LogTruncations    uint64 `json:"log_truncations"`
	ArchivedSegments  uint64 `json:"archived_segments"`

	// Degradation ladder (0 = healthy; 1 coalesce, 2 defer perceive, 3 disable
	// optional analysis, 4 halt) and audit counters.
	DegLevel       uint8  `json:"deg_level"`
	BudgetTrips    uint64 `json:"budget_trips"`
	DegradedCount  uint64 `json:"degraded_count"`
	RecoveredCount uint64 `json:"recovered_count"`

	// SensitiveIngest counts perceived items flagged sensitive_unclassified.
	SensitiveIngest uint64 `json:"sensitive_ingest"`
	Briefings       uint64 `json:"briefings"`
	ResumeNotes     uint64 `json:"resume_notes"`
	Planned         uint64 `json:"planned"`
	SleepCount      uint64 `json:"sleep_count"`

	// Prediction accountability: Buddy forecasts its next meaningful action and
	// verifies it, so it can report how well it knows itself.
	PredPending    bool   `json:"pred_pending"`
	PredAction     Action `json:"pred_action"`
	PredDeadlineMs int64  `json:"pred_deadline_ms"`
	PredHits       uint64 `json:"pred_hits"`
	PredMisses     uint64 `json:"pred_misses"`

	// Commitment slot (B2): one active voluntary intention (closed action +
	// target) with an awake-seconds deadline, plus kept/broken audit counters.
	CommitmentActive    bool    `json:"commitment_active"`
	CommitmentAction    Action  `json:"commitment_action"`
	CommitmentTarget    string  `json:"commitment_target"`
	CommitmentDeadlineS float64 `json:"commitment_deadline_s"`
	CommitmentsKept     uint64  `json:"commitments_kept"`
	CommitmentsBroken   uint64  `json:"commitments_broken"`

	// Async effect delivery (B1): the one in-flight effect id (empty when no
	// async effect is running; blocks new deliberate effects) and audit counters.
	ActiveEffectID  string `json:"active_effect_id,omitempty"`
	EffectsStarted  uint64 `json:"effects_started"`
	OutcomesUnknown uint64 `json:"outcomes_unknown"`

	// Persistent operator goals (C-tier memory/persistence): bounded slice,
	// cloned copy-on-write with the other collections.
	Goals []Goal `json:"goals,omitempty"`

	// C-tier dreaming: asleep-time memory recombination. Dreams counts Dreamed
	// events, LastDreamRefs holds the most recent dream's (<=3) references, and
	// NextDreamS is the asleep-seconds threshold for the next dream episode.
	Dreams        uint64  `json:"dreams"`
	LastDreamRefs []Ref   `json:"last_dream_refs,omitempty"`
	NextDreamS    float64 `json:"next_dream_s"`

	// C-tier hierarchical life stage (see stage.go): a leaf path such as
	// "awake.exploring", "asleep.dreaming", "halted.waiting", "dead".
	Stage string `json:"stage,omitempty"`

	// C-tier social: bounded peer table (metadata only, no message text) and
	// inbound/outbound interaction counters. LastPeer/LastPeerHash record the most
	// recent inbound message for provenance.
	Peers          []Peer `json:"peers,omitempty"`
	SocialReceived uint64 `json:"social_received,omitempty"`
	SocialSent     uint64 `json:"social_sent,omitempty"`
	LastPeer       string `json:"last_peer,omitempty"`
	LastPeerHash   string `json:"last_peer_hash,omitempty"`

	// C-tier broader persistent state: bounded operator-curated memories
	// (cloned copy-on-write with the other collections; forgetting removes active
	// entries while the log retains them).
	Memories []Memory `json:"memories,omitempty"`

	Dead bool `json:"dead"`

	// Optional advisory LLM think-organ state; nil keeps legacy snapshots and
	// checksums byte-identical (omitempty). Cloned copy-on-write.
	LLM *LLMState `json:"llm,omitempty"`

	// Optional minimal deterministic habitat state; nil when disabled so legacy
	// snapshots/checksums stay byte-identical. Cloned copy-on-write.
	Habitat *habitat.State `json:"habitat,omitempty"`

	// Optional workspace world-adapter state; nil when disabled so legacy
	// snapshots/checksums stay byte-identical. Cloned copy-on-write.
	World *WorldState `json:"world,omitempty"`

	// Optional bounded action-loop plan; nil when no plan is active so legacy
	// snapshots/checksums stay byte-identical. Cloned copy-on-write.
	Plan *Plan `json:"plan,omitempty"`
}

// LLMState is bounded advisory think-organ audit/state.
type LLMState struct {
	NextDueAwakeS      float64 `json:"next_due_awake_s,omitempty"`
	Pending            bool    `json:"pending,omitempty"`
	PendingID          string  `json:"pending_id,omitempty"`
	PendingTick        uint64  `json:"pending_tick,omitempty"`
	DeadlineMs         int64   `json:"deadline_ms,omitempty"`
	Requests           uint64  `json:"requests,omitempty"`
	Completed          uint64  `json:"completed,omitempty"`
	Failed             uint64  `json:"failed,omitempty"`
	Timeouts           uint64  `json:"timeouts,omitempty"`
	Ignored            uint64  `json:"ignored,omitempty"`
	LastRecommendation string  `json:"last_recommendation,omitempty"`
	LastConfidence     float64 `json:"last_confidence,omitempty"`
	LastReason         string  `json:"last_reason,omitempty"`
	LastModel          string  `json:"last_model,omitempty"`
	LastPromptSHA256   string  `json:"last_prompt_sha256,omitempty"`
	LastInputTokens    int64   `json:"last_input_tokens,omitempty"`
	LastOutputTokens   int64   `json:"last_output_tokens,omitempty"`
	LastDurationMs     int64   `json:"last_duration_ms,omitempty"`
	LastRequestTick    uint64  `json:"last_request_tick,omitempty"`
	LastResultTick     uint64  `json:"last_result_tick,omitempty"`

	// Action-loop policy state (ADR-059): the last accepted completion id, the
	// id consumed by the policy engine, bounded applied/rejected counters and
	// the last decision summary. All omitempty keep advisory/legacy state and
	// snapshots byte-identical.
	LastThinkID        string `json:"last_think_id,omitempty"`
	PolicyConsumedID   string `json:"policy_consumed_id,omitempty"`
	PolicyApplied      uint64 `json:"policy_applied,omitempty"`
	PolicyRejected     uint64 `json:"policy_rejected,omitempty"`
	LastPolicyProposal string `json:"last_policy_proposal,omitempty"`
	LastPolicyAction   string `json:"last_policy_action,omitempty"`
	LastPolicyReason   string `json:"last_policy_reason,omitempty"`
	LastPolicyEffect   string `json:"last_policy_effect,omitempty"`
	// LastPlan/LastGoalID carry the schema-3 plan proposal of the last accepted
	// completion until the policy engine consumes it.
	LastPlan   []string `json:"last_plan,omitempty"`
	LastGoalID string   `json:"last_goal_id,omitempty"`
}

// Peer is one remembered social interlocutor (bounded by PeerCap).
type Peer struct {
	ID       string `json:"id"`
	Received uint64 `json:"received"`
	Sent     uint64 `json:"sent"`
	LastSeq  uint64 `json:"last_seq,omitempty"`
}

func NewState() State {
	return State{
		Stage: initialStage(),
		Mode:  ModeAwake,
		// A newborn is maximally curious: curiosity starts at 1.0 so novelty is
		// salient from the first moment, and drops as things are noticed.
		Curiosity:    Drive{Deficit: 1.0},
		Seen:         map[string]uint64{},
		SeenOrder:    nil,
		AppliedIDs:   map[string]bool{},
		AppliedOrder: nil,
	}
}

func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func (s State) Clone() State {
	c := s
	if s.Seen != nil {
		c.Seen = make(map[string]uint64, len(s.Seen))
		for k, v := range s.Seen {
			c.Seen[k] = v
		}
	}
	c.SeenOrder = cloneSlice(s.SeenOrder)
	c.JournalRefs = cloneSlice(s.JournalRefs)
	if s.AppliedIDs != nil {
		c.AppliedIDs = make(map[string]bool, len(s.AppliedIDs))
		for k, v := range s.AppliedIDs {
			c.AppliedIDs[k] = v
		}
	}
	c.AppliedOrder = cloneSlice(s.AppliedOrder)
	c.Goals = cloneSlice(s.Goals)
	c.LastDreamRefs = cloneSlice(s.LastDreamRefs)
	c.Peers = cloneSlice(s.Peers)
	c.Memories = cloneSlice(s.Memories)
	if s.LLM != nil {
		v := *s.LLM
		v.LastPlan = cloneSlice(s.LLM.LastPlan)
		c.LLM = &v
	}
	if s.Habitat != nil {
		v := *s.Habitat
		c.Habitat = &v
	}
	if s.World != nil {
		v := *s.World
		v.Pending = cloneSlice(s.World.Pending)
		v.Queued = cloneSlice(s.World.Queued)
		c.World = &v
	}
	if s.Plan != nil {
		v := *s.Plan
		v.Steps = cloneSlice(s.Plan.Steps)
		c.Plan = &v
	}
	return c
}
