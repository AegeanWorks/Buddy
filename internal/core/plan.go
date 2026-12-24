package core

import "strings"

const (
	// PlanMaxSteps bounds a model-proposed plan (schema 3).
	PlanMaxSteps = 4
	// PlanMaxAgeTicks bounds how long a plan may go without progress before it
	// is cleared as stale (checked only when the plan is ready to execute).
	PlanMaxAgeTicks = 8
)

// Closed PlanCleared reasons.
const (
	PlanClearCompleted   = "completed"
	PlanClearFailed      = "failed"
	PlanClearStale       = "stale"
	PlanClearHalted      = "halted"
	PlanClearGoalRetired = "goal_retired"
	PlanClearSuperseded  = "superseded"
)

// Plan is one bounded multi-step plan adopted from a ThinkCompleted result and
// bound (optionally) to an existing operator goal. Nil when no plan is active so
// legacy snapshots/checksums stay byte-identical. Cloned copy-on-write.
type Plan struct {
	ID          string   `json:"id"`
	ThinkID     string   `json:"think_id"`
	GoalID      string   `json:"goal_id,omitempty"`
	Steps       []string `json:"steps"`
	Next        int      `json:"next,omitempty"`
	CreatedTick uint64   `json:"created_tick"`
	UpdatedTick uint64   `json:"updated_tick"`
}

// ValidPlanID reports whether id has the closed plan-id shape p-<16 hex>.
func ValidPlanID(id string) bool {
	return len(id) == 18 && strings.HasPrefix(id, "p-") && validHexExact(id[2:], 16)
}

// ValidPlanStep reports whether v may appear in a plan: any action-loop
// recommendation except abstain (which declines action rather than doing one).
func ValidPlanStep(v string) bool {
	return v != LLMRecommendationAbstain && ValidLLMRecommendation(v)
}

func equalPlanSteps(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ValidPlanClearReason reports whether r is a closed PlanCleared reason.
func ValidPlanClearReason(r string) bool {
	switch r {
	case PlanClearCompleted, PlanClearFailed, PlanClearStale, PlanClearHalted,
		PlanClearGoalRetired, PlanClearSuperseded:
		return true
	default:
		return false
	}
}

// ValidPlan reports whether a folded plan is internally coherent: valid id/think/goal,
// 1..PlanMaxSteps valid steps, Next inside the remaining steps, and monotone ticks.
func ValidPlan(p *Plan) bool {
	if p == nil {
		return true
	}
	if !ValidPlanID(p.ID) || !ValidThinkID(p.ThinkID) {
		return false
	}
	if p.GoalID != "" && !ValidOperatorID(p.GoalID) {
		return false
	}
	if len(p.Steps) == 0 || len(p.Steps) > PlanMaxSteps {
		return false
	}
	for _, s := range p.Steps {
		if !ValidPlanStep(s) {
			return false
		}
	}
	if p.Next < 0 || p.Next >= len(p.Steps) {
		return false
	}
	if p.CreatedTick == 0 || p.UpdatedTick < p.CreatedTick {
		return false
	}
	return true
}
