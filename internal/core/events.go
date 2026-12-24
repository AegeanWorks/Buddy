package core

import "buddy/internal/habitat"

type Event interface {
	Kind() string
}

type Genesis struct {
	OrganismID   string `json:"organism_id"`
	SoftIdentity string `json:"soft_identity"`
	ConfigHash   string `json:"config_hash"`
}

type Tick struct {
	Ts int64 `json:"ts"`
	Dt int64 `json:"dt"`
}

type Perceived struct {
	Source string `json:"source"`
	// From is the sanitized peer id for Source=="social" messages; empty for
	// inbox files. It is untrusted metadata (filename prefix), never control.
	From    string `json:"from,omitempty"`
	Hash    string `json:"hash"`
	Size    int64  `json:"size"`
	IsNovel bool   `json:"is_novel"`

	// Classification is the ingest label (e.g. "sensitive_unclassified"); only
	// this label is logged. Preview is memory-only (json:"-") per P9.
	Classification string `json:"classification,omitempty"`
	Preview        string `json:"-"`
}

type NovelIgnored struct {
	Hash     string  `json:"hash"`
	Salience float64 `json:"salience"`
}

// EffectRequested is LOG-ONLY by design: it is an audit/ordering record emitted
// before the shell runs an effect and folds as a state no-op (reducer-delta
// exempt); state changes happen on EffectPlanned/EffectStarted/EffectDone.
type EffectRequested struct {
	ID       string        `json:"id"`
	Type     string        `json:"type"`
	KindName string        `json:"kind"`
	Delivery DeliveryClass `json:"delivery,omitempty"`
	// To is the sanitized peer id for write-message effects (empty otherwise).
	To string `json:"to,omitempty"`
	// TaskHash is the hashed workspace task this request answers (world-request
	// effects only; empty otherwise).
	TaskHash string `json:"task_hash,omitempty"`
}

type EffectPlanned struct {
	ID          string `json:"id"`
	Type        string `json:"type"`
	Path        string `json:"path"`
	ContentHash string `json:"content_hash"`
	// To carries the peer id through boot orphan reconciliation for recovered
	// write-message effects.
	To string `json:"to,omitempty"`
	// TaskHash carries the addressed task hash through planning and boot orphan
	// reconciliation for recovered world-request effects.
	TaskHash string `json:"task_hash,omitempty"`
}

type EffectDone struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Path   string `json:"path"`
	Hash   string `json:"hash"`
	Reason string `json:"reason"`
	// Type distinguishes write-journal (default when empty, legacy records) from
	// write-message/world-request; To carries the peer id so sent counts replay
	// deterministically; TaskHash carries the answered workspace task hash.
	Type     string `json:"type,omitempty"`
	To       string `json:"to,omitempty"`
	TaskHash string `json:"task_hash,omitempty"`
}

// PolicyDecision is the log-only record of how a completed think result was
// applied to action selection on a quiet awake Tick (action loop, ADR-059).
// Folded state is unchanged by this record (state changes are carried by the
// governed Tick/effects); it makes every policy choice or rejection auditable
// and replay-stable.
type PolicyDecision struct {
	ThinkID  string `json:"think_id"`
	Proposal string `json:"proposal"`
	Action   string `json:"action,omitempty"`
	Applied  bool   `json:"applied"`
	Reason   string `json:"reason"`
	// Effect is the closed effect type an applied effect intent resolves to
	// (write-journal/write-message/world-request); empty for non-effect actions.
	Effect string `json:"effect,omitempty"`
	// PlanID/StepIndex identify a plan-step decision (ADR-061). A plan-step
	// decision advances or clears the active plan in the fold; an adoption
	// decision has Action=="plan" and no PlanID (followed by PlanSet).
	PlanID    string `json:"plan_id,omitempty"`
	StepIndex int    `json:"step_index,omitempty"`
	// Tick is the TickCount of the Tick that emitted this decision (stamped so
	// plan UpdatedTick is deterministic independent of batch boundaries).
	Tick uint64 `json:"tick,omitempty"`
}

// PlanSet adopts a bounded multi-step plan proposed by a completed think result.
// It folds to State.Plan only when the current LastThinkID matches ThinkID and no
// plan is active; the preceding PolicyDecision{Action:"plan"} consumes the advice.
type PlanSet struct {
	ID      string   `json:"id"`
	ThinkID string   `json:"think_id"`
	GoalID  string   `json:"goal_id,omitempty"`
	Steps   []string `json:"steps"`
	// CreatedTick is the TickCount of the adopting Tick (deterministic plan
	// CreatedTick/UpdatedTick independent of batch boundaries).
	CreatedTick uint64 `json:"created_tick,omitempty"`
}

// PlanCleared clears the active plan (matching ID) for an external reason
// (halted/stale/goal_retired/superseded). Step completion/failure clears the plan
// via the step PolicyDecision fold.
type PlanCleared struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// WorldResult is the outcome of a submitted workspace request returned through
// the adapter's results channel. It is state-affecting only when it matches a
// pending request id and task hash; unmatched, stale or invalid results are
// state no-ops (forged/foreign files can never change state).
type WorldResult struct {
	RequestID string `json:"request_id"`
	TaskHash  string `json:"task_hash"`
	OK        bool   `json:"ok"`
	Code      string `json:"code"`
}

// EffectStarted marks the launch of an async effect (delivery class Async)
// after its EffectPlanned record and reserve lease are durably in place.
type EffectStarted struct {
	ID string `json:"id"`
}

// OutcomeUnknown is surfaced when an async effect started (or held a reserve
// lease) but boot reconciliation could not verify its artifact: never guessed,
// folds to Halt like a failed effect.
type OutcomeUnknown struct {
	ID     string `json:"id"`
	Path   string `json:"path,omitempty"`
	Reason string `json:"reason"`
}

type Wake struct {
	Cause Cause `json:"cause"`
}

// Slept marks the transition into Asleep. Emitting it makes the log
// self-sufficient: sleep is a real, countable action in the trace (used by
// narrative and by corpse-check over a real run), not an unrecorded mode flip.
type Slept struct {
	Energy float64 `json:"energy"`
}

// Committed records the organism taking a voluntary commitment (B2 commitment
// slot): a single active intention with a closed action and target (a noticed
// content hash or the constant "self") and an awake-seconds deadline.
type Committed struct {
	Action    Action  `json:"action"`
	Target    string  `json:"target"`
	DeadlineS float64 `json:"deadline_s"`
}

// CommitmentKept resolves an active commitment that was fulfilled (journal
// effect completed).
type CommitmentKept struct {
	Action Action `json:"action"`
	Target string `json:"target"`
}

// CommitmentBroken resolves an active commitment that failed or expired.
type CommitmentBroken struct {
	Action Action `json:"action"`
	Target string `json:"target"`
	Reason string `json:"reason"`
}

// GoalSet adds or replaces a persistent operator goal (C-tier memory). Goal
// text comes only from the trusted operator CLI, never from perceived input.
type GoalSet struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	Provenance string `json:"provenance"`
	Mutability string `json:"mutability"`
	Ts         int64  `json:"ts,omitempty"`
}

// GoalRetired removes a persistent goal by id. Provenance is optional for
// legacy records; new operator CLI writes set Provenance=operator.
type GoalRetired struct {
	ID         string `json:"id"`
	Provenance string `json:"provenance,omitempty"`
}

// Remembered adds or replaces a persistent operator memory note (C-tier broader
// persistent state). Text comes only from the trusted operator CLI; forgetting
// removes the active entry while the log keeps it as history.
type Remembered struct {
	ID         string `json:"id"`
	Text       string `json:"text"`
	Provenance string `json:"provenance"`
	Ts         int64  `json:"ts,omitempty"`
}

// Forgotten removes a persistent memory by id from active state (archived in log).
// Provenance is optional for legacy records; new operator CLI writes set it.
type Forgotten struct {
	ID         string `json:"id"`
	Provenance string `json:"provenance,omitempty"`
}

// Dreamed records one deterministic sleep-time memory recombination episode
// (C-tier dreaming): up to three referenced Seen/Journal memories (hashes only,
// no free text or perception preview).
type Dreamed struct {
	Ts   int64 `json:"ts,omitempty"`
	Refs []Ref `json:"refs,omitempty"`
}

// ParamTuned is logged self-improvement (P8: growth is logged evolution). The
// organism adjusted one of its own behavioural parameters, within operator-set
// bounds; the event records from/to, why, and the measurement that justified it,
// so replay and audit see the change (and can tell converged from clamped).
type ParamTuned struct {
	Param    string  `json:"param"`
	From     float64 `json:"from"`
	To       float64 `json:"to"`
	Reason   string  `json:"reason"`
	RatePerH float64 `json:"rate_per_h,omitempty"`
	Actions  int     `json:"actions,omitempty"`
	WindowS  float64 `json:"window_s,omitempty"`
	Clamped  bool    `json:"clamped,omitempty"`
}

type Resume struct {
	Cause Cause `json:"cause"`
}

type Halted struct {
	Reason HaltReason `json:"reason"`
}

type Briefing struct {
	OrganismID string `json:"organism_id"`
}

type ResumeNote struct {
	Ts        int64  `json:"ts"`
	LastMode  Mode   `json:"last_mode"`
	TickCount uint64 `json:"tick_count"`
}

type Dead struct {
	Ts     int64      `json:"ts"`
	Reason HaltReason `json:"reason"`
}

type ClockJump struct {
	Dt int64 `json:"dt"`
}

// LogTruncated records the one sanctioned cut (P8): a torn/corrupt tail of the
// event log was cut off on boot, so the chain resumes from the last valid record.
// It is logged so the cut itself is part of the (now shorter) valid history.
type LogTruncated struct {
	BytesRemoved int64  `json:"bytes_removed"`
	ResumedAtSeq uint64 `json:"resumed_at_seq"`
}

// SegmentArchived records a retention archive (P8): the active log segment was
// archived to an immutable segment file, and a snapshot lets the organism
// continue from the archived head. It is logged evolution; folding it counts the
// archive.
type SegmentArchived struct {
	Segment  string `json:"segment"`
	FirstSeq uint64 `json:"first_seq"`
	LastSeq  uint64 `json:"last_seq"`
	Records  int    `json:"records"`
}

// BudgetTrip is a LOGGED budget overrun: a tick ran over its work budget and the
// degradation ladder reacted. Never silent.
type BudgetTrip struct {
	WorkMs   int64 `json:"work_ms"`
	BudgetMs int64 `json:"budget_ms"`
}

// Degraded enters a rung of the degradation ladder (reversible; see Recovered).
// Level: 1=coalesce ticks, 2=defer (rate-limit) perceive, 3=disable optional
// analysis, 4=halt.
type Degraded struct {
	Level   uint8  `json:"level"`
	SinceMs int64  `json:"since_ms"`
	Reason  string `json:"reason"`
}

// Recovered drops back down the ladder after healthy ticks (level 0 = healthy).
type Recovered struct {
	Level uint8 `json:"level"`
}

// PredictionChecked is a LOG-ONLY record: it documents that a forecast was
// verified, but it never mutates state when folded (the check itself is applied
// inline during the Tick that resolves it). Exempt from reducer-delta by design.
type PredictionChecked struct {
	Matched   bool   `json:"matched"`
	Predicted Action `json:"predicted"`
	Actual    Action `json:"actual"`
	Reason    string `json:"reason"` // "action" or "timeout"
}

// Think organ events (advisory-only). ThinkRequested/ThinkTimedOut are
// reducer-emitted state events; ThinkCompleted/ThinkFailed are shell-appended
// after an async provider call. No free-form model text is stored.
type ThinkRequested struct {
	ID            string  `json:"id"`
	RequestTick   uint64  `json:"request_tick"`
	DeadlineMs    int64   `json:"deadline_ms"`
	NextDueAwakeS float64 `json:"next_due_awake_s"`
}

type ThinkCompleted struct {
	ID             string  `json:"id"`
	Recommendation string  `json:"recommendation"`
	Confidence     float64 `json:"confidence"`
	Reason         string  `json:"reason"`
	Model          string  `json:"model,omitempty"`
	PromptSHA256   string  `json:"prompt_sha256,omitempty"`
	InputTokens    int64   `json:"input_tokens,omitempty"`
	OutputTokens   int64   `json:"output_tokens,omitempty"`
	DurationMs     int64   `json:"duration_ms,omitempty"`
	// Optional bounded multi-step plan (schema 3, ADR-061) and the operator goal
	// it is bound to (must exist in State.Goals when non-empty).
	Plan   []string `json:"plan,omitempty"`
	GoalID string   `json:"goal_id,omitempty"`
}

type ThinkFailed struct {
	ID           string `json:"id"`
	Failure      string `json:"failure"`
	Model        string `json:"model,omitempty"`
	PromptSHA256 string `json:"prompt_sha256,omitempty"`
	InputTokens  int64  `json:"input_tokens,omitempty"`
	OutputTokens int64  `json:"output_tokens,omitempty"`
	DurationMs   int64  `json:"duration_ms,omitempty"`
}

type ThinkTimedOut struct {
	ID string `json:"id"`
}

// HabitatAction is one closed habitat-world transition (move/forage/eat). It is
// state-affecting; the reducer emits it on a quiet awake tick and folds it via
// the logged event sequence.
type HabitatAction struct {
	Action habitat.Action `json:"action"`
}

func (Genesis) Kind() string           { return "Genesis" }
func (Tick) Kind() string              { return "Tick" }
func (Perceived) Kind() string         { return "Perceived" }
func (NovelIgnored) Kind() string      { return "NovelIgnored" }
func (EffectRequested) Kind() string   { return "EffectRequested" }
func (EffectPlanned) Kind() string     { return "EffectPlanned" }
func (EffectStarted) Kind() string     { return "EffectStarted" }
func (EffectDone) Kind() string        { return "EffectDone" }
func (OutcomeUnknown) Kind() string    { return "OutcomeUnknown" }
func (Wake) Kind() string              { return "Wake" }
func (Slept) Kind() string             { return "Slept" }
func (Committed) Kind() string         { return "Committed" }
func (CommitmentKept) Kind() string    { return "CommitmentKept" }
func (CommitmentBroken) Kind() string  { return "CommitmentBroken" }
func (GoalSet) Kind() string           { return "GoalSet" }
func (GoalRetired) Kind() string       { return "GoalRetired" }
func (Remembered) Kind() string        { return "Remembered" }
func (Forgotten) Kind() string         { return "Forgotten" }
func (Dreamed) Kind() string           { return "Dreamed" }
func (ParamTuned) Kind() string        { return "ParamTuned" }
func (Resume) Kind() string            { return "Resume" }
func (Halted) Kind() string            { return "Halted" }
func (Briefing) Kind() string          { return "Briefing" }
func (ResumeNote) Kind() string        { return "ResumeNote" }
func (Dead) Kind() string              { return "Dead" }
func (ClockJump) Kind() string         { return "ClockJump" }
func (LogTruncated) Kind() string      { return "LogTruncated" }
func (SegmentArchived) Kind() string   { return "SegmentArchived" }
func (BudgetTrip) Kind() string        { return "BudgetTrip" }
func (Degraded) Kind() string          { return "Degraded" }
func (Recovered) Kind() string         { return "Recovered" }
func (PredictionChecked) Kind() string { return "PredictionChecked" }
func (ThinkRequested) Kind() string    { return "ThinkRequested" }
func (ThinkCompleted) Kind() string    { return "ThinkCompleted" }
func (ThinkFailed) Kind() string       { return "ThinkFailed" }
func (ThinkTimedOut) Kind() string     { return "ThinkTimedOut" }
func (HabitatAction) Kind() string     { return "HabitatAction" }
func (WorldResult) Kind() string       { return "WorldResult" }
func (PolicyDecision) Kind() string    { return "PolicyDecision" }
func (PlanSet) Kind() string           { return "PlanSet" }
func (PlanCleared) Kind() string       { return "PlanCleared" }
