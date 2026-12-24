package think

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"

	"buddy/internal/config"
	"buddy/internal/core"
	"buddy/internal/habitat"
	"buddy/internal/shell/perceive"
)

type promptGoal struct {
	ID         string `json:"id"`
	Mutability string `json:"mutability"`
	Text       string `json:"text"`
}

type promptMemory struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type promptHabitat struct {
	Place      string  `json:"place"`
	Hunger     float64 `json:"hunger"`
	Carrying   int     `json:"carrying"`
	GroveYield int     `json:"grove_yield"`
	Regrowing  bool    `json:"regrowing"`
}

type promptWorld struct {
	Adapter        string `json:"adapter"`
	Pending        int    `json:"pending"`
	Queued         int    `json:"queued"`
	LastResultCode string `json:"last_result_code,omitempty"`
}

type promptDocument struct {
	SchemaVersion          int            `json:"schema_version"`
	AllowedRecommendations []string       `json:"allowed_recommendations"`
	AllowedReasons         []string       `json:"allowed_reasons"`
	OrganismID             string         `json:"organism_id,omitempty"`
	Mode                   string         `json:"mode"`
	Stage                  string         `json:"stage,omitempty"`
	EnergyDeficit          float64        `json:"energy_deficit"`
	CuriosityDeficit       float64        `json:"curiosity_deficit"`
	AwakeSeconds           float64        `json:"awake_seconds"`
	AsleepSeconds          float64        `json:"asleep_seconds"`
	LivedSeconds           float64        `json:"lived_seconds"`
	IdleSeconds            float64        `json:"idle_seconds"`
	IdleWindowS            float64        `json:"idle_window_s"`
	TickCount              uint64         `json:"tick_count"`
	SleepCount             uint64         `json:"sleep_count"`
	JournalCount           uint64         `json:"journal_count"`
	SeenCount              int            `json:"seen_count"`
	PredictionHits         uint64         `json:"prediction_hits"`
	PredictionMisses       uint64         `json:"prediction_misses"`
	CommitmentActive       bool           `json:"commitment_active"`
	CommitmentAction       string         `json:"commitment_action,omitempty"`
	CommitmentTargetKind   string         `json:"commitment_target_kind,omitempty"`
	CommitmentTarget       string         `json:"commitment_target,omitempty"`
	PendingNotice          bool           `json:"pending_notice"`
	DegLevel               uint8          `json:"deg_level"`
	Dreams                 uint64         `json:"dreams"`
	SocialReceived         uint64         `json:"social_received"`
	SocialSent             uint64         `json:"social_sent"`
	LastAction             string         `json:"last_action"`
	Goals                  []promptGoal   `json:"goals,omitempty"`
	Memories               []promptMemory `json:"memories,omitempty"`

	// Action-loop (schema 3) fields. Trailing and omitempty so advisory v1
	// prompts stay byte-identical (golden digest stable).
	AllowedActions    []string       `json:"allowed_actions,omitempty"`
	PendingNoticeKind string         `json:"pending_notice_kind,omitempty"`
	IdleWindowElapsed *bool          `json:"idle_window_elapsed,omitempty"`
	Habitat           *promptHabitat `json:"habitat,omitempty"`
	World             *promptWorld   `json:"world,omitempty"`
	PlanActive        bool           `json:"plan_active,omitempty"`
	PlanGoalID        string         `json:"plan_goal_id,omitempty"`
	PlanRemaining     []string       `json:"plan_remaining_steps,omitempty"`
}

func allowedRecommendations() []string {
	return []string{
		core.LLMRecommendationNoticed,
		core.LLMRecommendationSelf,
		core.LLMRecommendationRest,
		core.LLMRecommendationWait,
		core.LLMRecommendationAbstain,
	}
}

func actionLoopRecommendations() []string {
	return append(allowedRecommendations(),
		core.LLMRecommendationMove, core.LLMRecommendationForage, core.LLMRecommendationEat,
		core.LLMRecommendationJournal, core.LLMRecommendationReply, core.LLMRecommendationWorldRequest)
}

func allowedReasons() []string {
	return []string{
		core.LLMReasonNoveltyPending,
		core.LLMReasonIdleAlignment,
		core.LLMReasonLowEnergy,
		core.LLMReasonGoalFocus,
		core.LLMReasonOther,
	}
}

func actionLoopReasons() []string {
	return []string{
		core.LLMReasonNoveltyPending,
		core.LLMReasonIdleAlignment,
		core.LLMReasonLowEnergy,
		core.LLMReasonGoalFocus,
		core.LLMReasonHunger,
		core.LLMReasonWorldTask,
		core.LLMReasonOther,
	}
}

// allowedActionsFor advertises the closed actions that can currently take
// effect on this organism from the folded state: notice intents only when a
// compatible notice is pending, self only without a pending notice, body
// actions only with habitat enabled, and "plan" only when no plan is active.
func allowedActionsFor(st core.State, cfg config.Config) []string {
	out := []string{
		core.LLMRecommendationRest,
		core.PolicyActionWait,
		core.LLMRecommendationAbstain,
	}
	if st.PendingNotice != "" {
		out = append(out, core.LLMRecommendationNoticed, core.LLMRecommendationJournal)
		if st.PendingFrom != "" && core.ValidPeerID(st.PendingFrom) {
			out = append(out, core.LLMRecommendationReply)
		}
		if core.IsWorldSource(st.PendingSource) && core.WorldSourceEnabled(st.PendingSource, cfg) && core.ValidTaskHash(st.PendingNotice) {
			out = append(out, core.LLMRecommendationWorldRequest)
		}
	} else {
		out = append(out, core.LLMRecommendationSelf)
	}
	if cfg.HabitatEnabled {
		out = append(out, core.LLMRecommendationMove, core.LLMRecommendationForage, core.LLMRecommendationEat)
	}
	if st.Plan == nil || !core.ValidPlan(st.Plan) {
		out = append(out, core.PolicyActionPlan)
	}
	return out
}

func pendingNoticeKind(st core.State) string {
	if st.PendingNotice == "" {
		return "none"
	}
	if core.IsWorldSource(st.PendingSource) {
		return st.PendingSource
	}
	if st.PendingFrom != "" {
		return "social"
	}
	return "inbox"
}

func cleanPromptText(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "")
	var cleaned strings.Builder
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r == 0x2028 || r == 0x2029 {
			r = ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
			continue
		}
		cleaned.WriteRune(r)
	}
	s = perceive.RedactSensitive(strings.TrimSpace(cleaned.String()))
	if maxRunes < 0 {
		maxRunes = 0
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if n >= maxRunes {
			break
		}
		b.WriteRune(r)
		n++
	}
	return b.String()
}

func promptFloat(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	r := math.Round(v*1000) / 1000
	if r == 0 {
		return 0 // avoid -0
	}
	return r
}

func modeLabel(m core.Mode) string {
	switch m {
	case core.ModeAwake:
		return "awake"
	case core.ModeAsleep:
		return "asleep"
	case core.ModeHalt:
		return "halted"
	default:
		return "unknown"
	}
}

func actionLabel(a core.Action) string {
	switch a {
	case core.ActionIdle:
		return "idle"
	case core.ActionNoticed:
		return "noticed"
	case core.ActionSelf:
		return "self"
	case core.ActionSleep:
		return "sleep"
	default:
		return "unknown"
	}
}

func safeCommitmentTarget(st core.State) string {
	if !st.CommitmentActive {
		return ""
	}
	if st.CommitmentTarget == "self" {
		return "self"
	}
	if len(st.CommitmentTarget) != 64 {
		return ""
	}
	for i := 0; i < len(st.CommitmentTarget); i++ {
		c := st.CommitmentTarget[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return st.CommitmentTarget
}

func commitmentTargetKind(st core.State) string {
	if !st.CommitmentActive || st.CommitmentTarget == "" {
		return ""
	}
	switch safeCommitmentTarget(st) {
	case "self":
		return "self"
	case "":
		return "other"
	default:
		return "hash"
	}
}

// BuildPrompt returns a deterministic canonical JSON prompt document for the
// advisory (schema 1) think organ. It includes only safe self-state and
// sanitized/redacted operator goals/memories; no raw perceived content,
// previews, paths, config, endpoint, or API key.
func BuildPrompt(st core.State) ([]byte, error) {
	return marshalPromptDocument(buildPromptDocument(st))
}

// BuildPromptFor returns the prompt for the configured think mode: advisory
// schema 1 (byte-identical to BuildPrompt) or action-loop schema 3 when
// cfg.LLMEnabled && cfg.LLMActionLoop. The action-loop prompt adds only closed
// feature-derived actions/plan fields and safe summaries (pending-notice kind,
// idle-window flag, validated habitat/world counters); raw untrusted content
// never appears.
func BuildPromptFor(st core.State, cfg config.Config) ([]byte, error) {
	if !cfg.LLMEnabled || !cfg.LLMActionLoop {
		return BuildPrompt(st)
	}
	doc := buildPromptDocument(st)
	doc.SchemaVersion = ActionLoopPromptVersion
	doc.AllowedRecommendations = actionLoopRecommendations()
	doc.AllowedReasons = actionLoopReasons()
	doc.AllowedActions = allowedActionsFor(st, cfg)
	doc.PendingNoticeKind = pendingNoticeKind(st)
	idleElapsed := st.IdleSeconds >= core.IdleWindowFor(cfg, st)
	doc.IdleWindowElapsed = &idleElapsed
	if st.Plan != nil && core.ValidPlan(st.Plan) {
		doc.PlanActive = true
		doc.PlanGoalID = cleanPromptText(st.Plan.GoalID, core.OperatorIDMaxLen)
		doc.PlanRemaining = append([]string(nil), st.Plan.Steps[st.Plan.Next:]...)
	}
	if cfg.HabitatEnabled && st.Habitat != nil && habitat.Valid(*st.Habitat) {
		h := st.Habitat
		doc.Habitat = &promptHabitat{
			Place:      cleanPromptText(h.Place.String(), 16),
			Hunger:     promptFloat(h.Hunger),
			Carrying:   h.Carrying,
			GroveYield: h.GroveYield,
			Regrowing:  h.RegrowS > 0,
		}
	}
	if cfg.WorldAdapter != "" {
		w := &promptWorld{Adapter: cleanPromptText(cfg.WorldAdapter, 32)}
		if st.World != nil && core.ValidWorld(st.World) {
			w.Pending = len(st.World.Pending)
			w.Queued = len(st.World.Queued)
			w.LastResultCode = cleanPromptText(st.World.LastResultCode, 32)
		}
		doc.World = w
	}
	return marshalPromptDocument(doc)
}

func buildPromptDocument(st core.State) promptDocument {
	doc := promptDocument{
		SchemaVersion:          PromptVersion,
		AllowedRecommendations: allowedRecommendations(),
		AllowedReasons:         allowedReasons(),
		Mode:                   modeLabel(st.Mode),
		Stage:                  cleanPromptText(st.Stage, 80),
		EnergyDeficit:          promptFloat(st.Energy.Deficit),
		CuriosityDeficit:       promptFloat(st.Curiosity.Deficit),
		AwakeSeconds:           promptFloat(st.AwakeSeconds),
		AsleepSeconds:          promptFloat(st.AsleepSeconds),
		LivedSeconds:           promptFloat(st.LivedSeconds),
		IdleSeconds:            promptFloat(st.IdleSeconds),
		IdleWindowS:            promptFloat(st.IdleWindowS),
		TickCount:              st.TickCount,
		SleepCount:             st.SleepCount,
		JournalCount:           st.JournalCount,
		SeenCount:              len(st.Seen),
		PredictionHits:         st.PredHits,
		PredictionMisses:       st.PredMisses,
		CommitmentActive:       st.CommitmentActive,
		CommitmentTargetKind:   commitmentTargetKind(st),
		CommitmentTarget:       safeCommitmentTarget(st),
		PendingNotice:          st.PendingNotice != "",
		DegLevel:               st.DegLevel,
		Dreams:                 st.Dreams,
		SocialReceived:         st.SocialReceived,
		SocialSent:             st.SocialSent,
		LastAction:             actionLabel(st.LastAction),
	}
	doc.OrganismID = cleanPromptText(st.OrganismID, core.OperatorIDMaxLen)
	if st.CommitmentActive {
		doc.CommitmentAction = actionLabel(st.CommitmentAction)
	}
	for _, g := range st.Goals {
		if len(doc.Goals) >= core.GoalCap {
			break
		}
		doc.Goals = append(doc.Goals, promptGoal{
			ID:         cleanPromptText(g.ID, core.OperatorIDMaxLen),
			Mutability: cleanPromptText(g.Mutability, 16),
			Text:       cleanPromptText(g.Text, core.GoalTextMaxRunes),
		})
	}
	for _, m := range st.Memories {
		if len(doc.Memories) >= core.MemoryCap {
			break
		}
		doc.Memories = append(doc.Memories, promptMemory{
			ID:   cleanPromptText(m.ID, core.OperatorIDMaxLen),
			Text: cleanPromptText(m.Text, core.MemoryTextMaxRunes),
		})
	}
	return doc
}

func marshalPromptDocument(doc promptDocument) ([]byte, error) {
	data, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("marshal think prompt: %w", err)
	}
	for len(data) > MaxPromptBytes && (len(doc.Memories) > 0 || len(doc.Goals) > 0) {
		if len(doc.Memories) > 0 {
			doc.Memories = doc.Memories[:len(doc.Memories)-1]
		} else {
			doc.Goals = doc.Goals[:len(doc.Goals)-1]
		}
		data, err = json.Marshal(doc)
		if err != nil {
			return nil, fmt.Errorf("marshal think prompt: %w", err)
		}
	}
	if len(data) > MaxPromptBytes {
		return nil, fmt.Errorf("think prompt exceeds %d bytes", MaxPromptBytes)
	}
	return data, nil
}

// PromptDigest hashes the exact advisory system and user prompt text bound into
// the provider request/log record (not a hash of the HTTP envelope or key).
func PromptDigest(prompt []byte) string {
	return PromptDigestFor(SystemPrompt, prompt)
}

// PromptDigestFor hashes an explicit system prompt plus the user prompt text;
// the client uses the action-loop system prompt when that mode is configured.
func PromptDigestFor(systemPrompt string, prompt []byte) string {
	h := sha256.New()
	h.Write([]byte(systemPrompt))
	h.Write([]byte{0})
	h.Write(prompt)
	return hex.EncodeToString(h.Sum(nil))
}
