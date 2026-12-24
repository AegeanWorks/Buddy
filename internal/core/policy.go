package core

import (
	"math"

	"buddy/internal/config"
	"buddy/internal/habitat"
)

// policyAdvice is the unconsumed advice from the last completed think result.
type policyAdvice struct {
	id         string
	proposal   string
	confidence float64
	plan       []string
	goalID     string
}

// policyAdviceFor returns the unconsumed action-loop advice when the action loop
// is enabled and a valid ThinkCompleted id is available. Advisory-only organisms
// (LLMActionLoop false) never expose advice to the policy engine.
// consumedInBatch tracks a think id whose PolicyDecision was emitted earlier in
// this Reduce call but is not folded into LLMState until the emitted pass, so a
// multi-Tick batch cannot consume the same advice twice.
func (s *State) policyAdviceFor(cfg config.Config, consumedInBatch string) (policyAdvice, bool) {
	if !cfg.LLMEnabled || !cfg.LLMActionLoop || s.LLM == nil {
		return policyAdvice{}, false
	}
	if s.LLM.LastThinkID == "" || s.LLM.LastThinkID == s.LLM.PolicyConsumedID || s.LLM.LastThinkID == consumedInBatch {
		return policyAdvice{}, false
	}
	return policyAdvice{
		id:         s.LLM.LastThinkID,
		proposal:   s.LLM.LastRecommendation,
		confidence: s.LLM.LastConfidence,
		plan:       s.LLM.LastPlan,
		goalID:     s.LLM.LastGoalID,
	}, true
}

// bodyActionFor maps a closed body-action recommendation to its habitat action.
func bodyActionFor(proposal string) (habitat.Action, bool) {
	switch proposal {
	case LLMRecommendationMove:
		return habitat.ActionMove, true
	case LLMRecommendationForage:
		return habitat.ActionForage, true
	case LLMRecommendationEat:
		return habitat.ActionEat, true
	default:
		return habitat.ActionIdle, false
	}
}

// legalBodyAction reports whether the proposed body action would change a valid
// habitat state. It is the same applicability test the habitat fold uses.
func legalBodyAction(st habitat.State, proposal string) bool {
	a, ok := bodyActionFor(proposal)
	if !ok || !habitat.Valid(st) {
		return false
	}
	return habitat.Apply(st, a) != st
}

// noticeIntentEffect returns the concrete effect type a notice-based intent
// resolves to from the current pending notice, without mutating state.
func (s *State) noticeIntentEffect(cfg config.Config, intent string) (effect string, ok bool, reason string) {
	if !IsNoticeIntent(intent) {
		return "", false, PolicyReasonIllegalAction
	}
	if s.PendingNotice == "" {
		return "", false, PolicyReasonNoPendingNotice
	}
	switch intent {
	case LLMRecommendationNoticed:
		switch {
		case IsWorldSource(s.PendingSource) && WorldSourceEnabled(s.PendingSource, cfg):
			if !ValidTaskHash(s.PendingNotice) {
				return "", false, PolicyReasonWrongNoticeKind
			}
			return WorldEffectRequest, true, ""
		case s.PendingFrom != "":
			if !ValidPeerID(s.PendingFrom) {
				return "", false, PolicyReasonWrongNoticeKind
			}
			return "write-message", true, ""
		default:
			return "write-journal", true, ""
		}
	case LLMRecommendationJournal:
		return "write-journal", true, ""
	case LLMRecommendationReply:
		if s.PendingFrom == "" || !ValidPeerID(s.PendingFrom) {
			return "", false, PolicyReasonWrongNoticeKind
		}
		return "write-message", true, ""
	case LLMRecommendationWorldRequest:
		if !IsWorldSource(s.PendingSource) || !WorldSourceEnabled(s.PendingSource, cfg) || !ValidTaskHash(s.PendingNotice) {
			return "", false, PolicyReasonWrongNoticeKind
		}
		return WorldEffectRequest, true, ""
	default:
		return "", false, PolicyReasonIllegalAction
	}
}

// takeNoticeEffect consumes the pending notice and builds the closed effect
// request for an applied notice-based intent. Returns ok=false (and mutates
// nothing) if the intent is not legal from the current pending notice.
func (s *State) takeNoticeEffect(cfg config.Config, nowMs int64, intent string) (*EffectRequested, string, string, bool) {
	effect, ok, _ := s.noticeIntentEffect(cfg, intent)
	if !ok {
		return nil, "", "", false
	}
	hash := s.PendingNotice
	from := s.PendingFrom
	source := s.PendingSource
	s.PendingNotice = ""
	s.PendingFrom = ""
	s.PendingSource = ""
	s.LastNovelTsMs = nowMs
	switch intent {
	case LLMRecommendationNoticed:
		switch effect {
		case WorldEffectRequest:
			return &EffectRequested{ID: s.effectID(nowMs, "world:"+hash), Type: WorldEffectRequest, KindName: "noticed", TaskHash: hash, Delivery: WorldSourceDelivery(source)}, hash, effect, true
		case "write-message":
			return &EffectRequested{ID: s.effectID(nowMs, "reply:"+hash), Type: "write-message", KindName: "reply", To: from}, hash, effect, true
		default:
			return &EffectRequested{ID: s.effectID(nowMs, hash), Type: "write-journal", KindName: "noticed"}, hash, effect, true
		}
	case LLMRecommendationJournal:
		return &EffectRequested{ID: s.effectID(nowMs, "journal:"+hash), Type: "write-journal", KindName: "noticed"}, hash, effect, true
	case LLMRecommendationReply:
		return &EffectRequested{ID: s.effectID(nowMs, "reply:"+hash), Type: "write-message", KindName: "reply", To: from}, hash, effect, true
	case LLMRecommendationWorldRequest:
		return &EffectRequested{ID: s.effectID(nowMs, "world:"+hash), Type: WorldEffectRequest, KindName: "noticed", TaskHash: hash, Delivery: WorldSourceDelivery(source)}, hash, effect, true
	}
	return nil, "", "", false
}

// adviceGates applies the fixed staleness and confidence gates shared by direct
// advice and plan adoption. Returns "" when the gates pass; otherwise the
// rejection reason (the advice is still consumed).
func (s *State) adviceGates(adv policyAdvice) string {
	if s.TickCount > s.LLM.LastResultTick && s.TickCount-s.LLM.LastResultTick > PolicyMaxAgeTicks {
		return PolicyReasonStale
	}
	confOK := !math.IsNaN(adv.confidence) && !math.IsInf(adv.confidence, 0) &&
		adv.confidence >= 0 && adv.confidence <= 1
	if adv.proposal != LLMRecommendationAbstain && (!confOK || adv.confidence < PolicyMinConfidence) {
		return PolicyReasonLowConfidence
	}
	return ""
}

// evaluatePolicy resolves plain advice (no plan) into a PolicyDecision. When the
// proposal is a body action and habitat is enabled and the tick is quiet (no
// pending notice, idle window not elapsed), deferBody is true: the caller must
// apply or reject the action at the batch's end-of-batch habitat decision
// point so a later input HabitatAction in the same batch cannot leave the
// decision stale. skip=true means forged/corrupt advice is inert.
func (s *State) evaluatePolicy(cfg config.Config, adv policyAdvice) (dec PolicyDecision, deferBody bool, skip bool) {
	dec = PolicyDecision{ThinkID: adv.id, Proposal: adv.proposal}
	if s.LLM == nil || !ValidThinkID(adv.id) || !ValidLLMRecommendation(adv.proposal) {
		dec.Proposal = sanitizePolicyProposal(adv.proposal)
		dec.Reason = PolicyReasonAbstained
		return dec, false, true
	}
	if reason := s.adviceGates(adv); reason != "" {
		dec.Reason = reason
		return dec, false, false
	}
	switch {
	case adv.proposal == LLMRecommendationAbstain:
		dec.Reason = PolicyReasonAbstained
		return dec, false, false
	case IsNoticeIntent(adv.proposal):
		eff, ok, reason := s.noticeIntentEffect(cfg, adv.proposal)
		if !ok {
			dec.Reason = reason
			return dec, false, false
		}
		dec.Action = adv.proposal
		dec.Effect = eff
		dec.Applied = true
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case adv.proposal == LLMRecommendationSelf:
		if s.PendingNotice != "" {
			dec.Reason = PolicyReasonNoticePending
			return dec, false, false
		}
		dec.Action = LLMRecommendationSelf
		dec.Effect = "write-journal"
		dec.Applied = true
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case adv.proposal == LLMRecommendationRest:
		dec.Action = LLMRecommendationRest
		dec.Applied = true
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case adv.proposal == PolicyActionWait:
		dec.Action = PolicyActionWait
		dec.Applied = true
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case IsBodyRecommendation(adv.proposal):
		if !cfg.HabitatEnabled {
			dec.Reason = PolicyReasonHabitatDisabled
			return dec, false, false
		}
		if s.PendingNotice != "" || s.idlePastWindow(cfg) {
			dec.Reason = PolicyReasonBusy
			return dec, false, false
		}
		return dec, true, false
	default:
		dec.Reason = PolicyReasonAbstained
		return dec, false, false
	}
}

// evaluatePlanAdoption validates a plan-carrying advice. On success it returns
// a PolicyDecision{Action:"plan", Applied:true} and a PlanSet event; on rejection
// it returns a non-applied decision with the closed reason and no plan event.
func (s *State) evaluatePlanAdoption(cfg config.Config, adv policyAdvice, nowMs int64) (PolicyDecision, *PlanSet, bool) {
	dec := PolicyDecision{ThinkID: adv.id, Proposal: adv.proposal}
	if s.LLM == nil || !ValidThinkID(adv.id) || !ValidLLMRecommendation(adv.proposal) {
		dec.Proposal = sanitizePolicyProposal(adv.proposal)
		dec.Reason = PolicyReasonAbstained
		return dec, nil, false
	}
	if reason := s.adviceGates(adv); reason != "" {
		dec.Reason = reason
		return dec, nil, false
	}
	if adv.proposal == LLMRecommendationAbstain {
		dec.Reason = PolicyReasonAbstained
		return dec, nil, false
	}
	if len(adv.plan) == 0 || len(adv.plan) > PlanMaxSteps {
		dec.Reason = PolicyReasonPlanInvalid
		return dec, nil, false
	}
	for _, step := range adv.plan {
		if !ValidPlanStep(step) {
			dec.Reason = PolicyReasonPlanInvalid
			return dec, nil, false
		}
	}
	if adv.goalID != "" {
		found := false
		for _, g := range s.Goals {
			if g.ID == adv.goalID {
				found = true
				break
			}
		}
		if !found {
			dec.Reason = PolicyReasonUnknownGoal
			return dec, nil, false
		}
	}
	dec.Action = PolicyActionPlan
	dec.Applied = true
	dec.Reason = PolicyReasonOK
	planSet := &PlanSet{
		ID:      s.planID(nowMs, adv.id),
		ThinkID: adv.id,
		GoalID:  adv.goalID,
		Steps:   cloneSlice(adv.plan),
	}
	return dec, planSet, true
}

// localPlanView mirrors the plan state during one Reduce batch before emitted
// step decisions are folded, so multiple Ticks in one batch advance the plan
// exactly like one-Tick-per-batch live execution.
type localPlanView struct {
	id          string
	thinkID     string
	goalID      string
	steps       []string
	next        int
	createdTick uint64
	updatedTick uint64
}

// planBodyRequest carries a deferred plan body step to the end-of-batch habitat
// decision point (post-input habitat state).
type planBodyRequest struct {
	planID  string
	thinkID string
	step    string
	index   int
	tick    uint64
}

// stepOutcome is the resolved legality of one plan step before it is applied.
type stepOutcome struct {
	applied   bool
	effect    string
	reason    string
	deferBody bool
}

// evaluatePlanStep resolves a plan step's legality from current state without
// mutating it. Body steps are deferred to the end-of-batch habitat decision
// point so a later input HabitatAction in the same batch is respected.
func (s *State) evaluatePlanStep(cfg config.Config, step string) stepOutcome {
	if !ValidPlanStep(step) {
		return stepOutcome{reason: PolicyReasonPlanInvalid}
	}
	switch {
	case IsNoticeIntent(step):
		eff, ok, reason := s.noticeIntentEffect(cfg, step)
		if !ok {
			return stepOutcome{reason: reason}
		}
		return stepOutcome{applied: true, effect: eff, reason: PolicyReasonOK}
	case step == LLMRecommendationSelf:
		if s.PendingNotice != "" {
			return stepOutcome{reason: PolicyReasonNoticePending}
		}
		return stepOutcome{applied: true, effect: "write-journal", reason: PolicyReasonOK}
	case step == LLMRecommendationRest, step == PolicyActionWait:
		return stepOutcome{applied: true, reason: PolicyReasonOK}
	case IsBodyRecommendation(step):
		if !cfg.HabitatEnabled {
			return stepOutcome{reason: PolicyReasonHabitatDisabled}
		}
		if s.PendingNotice != "" || s.idlePastWindow(cfg) {
			return stepOutcome{reason: PolicyReasonBusy}
		}
		return stepOutcome{deferBody: true}
	default:
		return stepOutcome{reason: PolicyReasonPlanInvalid}
	}
}

func sanitizePolicyProposal(v string) string {
	if ValidLLMRecommendation(v) {
		return v
	}
	return ""
}
