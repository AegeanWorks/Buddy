package think

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode"

	"buddy/internal/core"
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

func allowedReasons() []string {
	return []string{
		core.LLMReasonNoveltyPending,
		core.LLMReasonIdleAlignment,
		core.LLMReasonLowEnergy,
		core.LLMReasonGoalFocus,
		core.LLMReasonOther,
	}
}

func cleanPromptText(s string, maxRunes int) string {
	s = strings.ToValidUTF8(s, "")
	s = perceive.RedactSensitive(s)
	s = strings.TrimSpace(s)
	if maxRunes < 0 {
		maxRunes = 0
	}
	var b strings.Builder
	n := 0
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' || r == 0x2028 || r == 0x2029 {
			r = ' '
		}
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
			continue
		}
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

// BuildPrompt returns a deterministic canonical JSON prompt document. It
// includes only safe self-state and sanitized/redacted operator goals/memories;
// no raw perceived content, previews, paths, config, endpoint, or API key.
func BuildPrompt(st core.State) ([]byte, error) {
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

// PromptDigest hashes the exact system and user prompt text bound into the
// provider request/log record (not a hash of the HTTP envelope or key).
func PromptDigest(prompt []byte) string {
	h := sha256.New()
	h.Write([]byte(SystemPrompt))
	h.Write([]byte{0})
	h.Write(prompt)
	return hex.EncodeToString(h.Sum(nil))
}
