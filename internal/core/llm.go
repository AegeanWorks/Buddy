package core

import (
	"math"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Closed advisory think-organ schema vocabulary. The shell parser and reducer
// validation both use these constants so invalid model output cannot enter state.
const (
	LLMRecommendationNoticed = "noticed"
	LLMRecommendationSelf    = "self"
	LLMRecommendationRest    = "rest"
	LLMRecommendationWait    = "wait"
	LLMRecommendationAbstain = "abstain"
	// Closed body-action recommendations, valid only for action-loop (schema 2)
	// prompts; advisory organisms keep the original five-item vocabulary.
	LLMRecommendationMove   = "move"
	LLMRecommendationForage = "forage"
	LLMRecommendationEat    = "eat"

	LLMReasonNoveltyPending = "novelty_pending"
	LLMReasonIdleAlignment  = "idle_alignment"
	LLMReasonLowEnergy      = "low_energy"
	LLMReasonGoalFocus      = "goal_focus"
	LLMReasonHunger         = "hunger"
	LLMReasonWorldTask      = "world_task"
	LLMReasonOther          = "other"

	// Policy decision reasons (PolicyDecision.Reason). ok accompanies Applied
	// decisions; every other reason is a rejection that falls back to the
	// deterministic policy (abstain hands control back without an override).
	PolicyReasonOK              = "ok"
	PolicyReasonAbstained       = "abstained"
	PolicyReasonStale           = "stale"
	PolicyReasonLowConfidence   = "low_confidence"
	PolicyReasonNoPendingNotice = "no_pending_notice"
	PolicyReasonNoticePending   = "notice_pending"
	PolicyReasonHabitatDisabled = "habitat_disabled"
	PolicyReasonIllegalAction   = "illegal_action"
	PolicyReasonBusy            = "busy"

	// PolicyMinConfidence and PolicyMaxAgeTicks are fixed v1 action-loop gates
	// (not config knobs): advice below the confidence floor is rejected, and
	// advice older than the tick age is stale so a model decision never fires
	// long after the context it saw.
	PolicyMinConfidence = 0.5
	PolicyMaxAgeTicks   = 4

	LLMFailureTimeout  = "timeout"
	LLMFailureHTTP     = "http"
	LLMFailureSchema   = "schema"
	LLMFailureConfig   = "config"
	LLMFailureCanceled = "canceled"
	LLMFailureOther    = "other"

	MaxLLMModelRunes = 64
	maxLLMStatValue  = int64(1_000_000_000)
)

func validHexExact(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			continue
		}
		return false
	}
	return true
}

func ValidThinkID(id string) bool {
	return len(id) == 18 && strings.HasPrefix(id, "t-") && validHexExact(id[2:], 16)
}

func ValidLLMRecommendation(v string) bool {
	switch v {
	case LLMRecommendationNoticed, LLMRecommendationSelf, LLMRecommendationRest,
		LLMRecommendationWait, LLMRecommendationAbstain,
		LLMRecommendationMove, LLMRecommendationForage, LLMRecommendationEat:
		return true
	default:
		return false
	}
}

// ValidAdvisoryRecommendation reports whether v is in the schema-1 advisory
// vocabulary (no body actions).
func ValidAdvisoryRecommendation(v string) bool {
	switch v {
	case LLMRecommendationNoticed, LLMRecommendationSelf, LLMRecommendationRest,
		LLMRecommendationWait, LLMRecommendationAbstain:
		return true
	default:
		return false
	}
}

func ValidLLMReason(v string) bool {
	switch v {
	case LLMReasonNoveltyPending, LLMReasonIdleAlignment, LLMReasonLowEnergy,
		LLMReasonGoalFocus, LLMReasonHunger, LLMReasonWorldTask, LLMReasonOther:
		return true
	default:
		return false
	}
}

// ValidAdvisoryReason reports whether v is in the schema-1 advisory reason
// vocabulary.
func ValidAdvisoryReason(v string) bool {
	switch v {
	case LLMReasonNoveltyPending, LLMReasonIdleAlignment, LLMReasonLowEnergy, LLMReasonGoalFocus, LLMReasonOther:
		return true
	default:
		return false
	}
}

// IsBodyRecommendation reports whether v is a habitat body action proposal.
func IsBodyRecommendation(v string) bool {
	return v == LLMRecommendationMove || v == LLMRecommendationForage || v == LLMRecommendationEat
}

// ValidPolicyAction reports whether v is a resolved PolicyDecision.Action:
// empty means no policy override (rejected/abstained/fallback); "wait" means an
// intentional idle tick; noticed/self/rest/move/forage/eat are applied actions.
func ValidPolicyAction(v string) bool {
	switch v {
	case "", PolicyActionWait, LLMRecommendationNoticed, LLMRecommendationSelf,
		LLMRecommendationRest, LLMRecommendationMove, LLMRecommendationForage, LLMRecommendationEat:
		return true
	default:
		return false
	}
}

// PolicyActionWait is the PolicyDecision.Action for an applied wait proposal.
const PolicyActionWait = "wait"

// ValidPolicyReason reports whether v is a closed PolicyDecision.Reason.
func ValidPolicyReason(v string) bool {
	switch v {
	case PolicyReasonOK, PolicyReasonAbstained, PolicyReasonStale, PolicyReasonLowConfidence,
		PolicyReasonNoPendingNotice, PolicyReasonNoticePending, PolicyReasonHabitatDisabled,
		PolicyReasonIllegalAction, PolicyReasonBusy:
		return true
	default:
		return false
	}
}

func ValidLLMFailure(v string) bool {
	switch v {
	case LLMFailureTimeout, LLMFailureHTTP, LLMFailureSchema, LLMFailureConfig,
		LLMFailureCanceled, LLMFailureOther:
		return true
	default:
		return false
	}
}

// ValidLLMModel reports whether label is bounded, control-free metadata. It may
// be empty for failures before a provider/model was selected.
func ValidLLMModel(label string) bool {
	if !utf8.ValidString(label) || utf8.RuneCountInString(label) > MaxLLMModelRunes {
		return false
	}
	for _, r := range label {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == 0x2028 || r == 0x2029 || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func ValidLLMPromptSHA256(hash string) bool {
	return hash == "" || validHexExact(hash, 64)
}

func validLLMConfidence(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= 1
}

func validLLMStat(v int64) bool {
	return v >= 0 && v <= maxLLMStatValue
}

func validThinkRequested(e ThinkRequested) bool {
	return ValidThinkID(e.ID) && e.DeadlineMs > 0 &&
		!math.IsNaN(e.NextDueAwakeS) && !math.IsInf(e.NextDueAwakeS, 0) && e.NextDueAwakeS >= 0
}

func validThinkCompleted(e ThinkCompleted) bool {
	return ValidThinkID(e.ID) && ValidLLMRecommendation(e.Recommendation) &&
		validLLMConfidence(e.Confidence) && ValidLLMReason(e.Reason) &&
		ValidLLMModel(e.Model) && validHexExact(e.PromptSHA256, 64) &&
		validLLMStat(e.InputTokens) && validLLMStat(e.OutputTokens) && validLLMStat(e.DurationMs)
}

func validThinkFailed(e ThinkFailed) bool {
	return ValidThinkID(e.ID) && ValidLLMFailure(e.Failure) &&
		ValidLLMModel(e.Model) && ValidLLMPromptSHA256(e.PromptSHA256) &&
		validLLMStat(e.InputTokens) && validLLMStat(e.OutputTokens) && validLLMStat(e.DurationMs)
}
