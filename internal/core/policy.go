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

// evaluatePolicy resolves a completed advice into a PolicyDecision. When the
// proposal is a body action and habitat is enabled and the tick is quiet (no
// pending notice, idle window not elapsed), deferBody is true: the caller must
// apply or reject the action at the last Tick's end-of-batch habitat decision
// point so a later input HabitatAction in the same batch cannot leave the
// decision stale. Every other case is final and consumed now.
func (s *State) evaluatePolicy(cfg config.Config, adv policyAdvice, lastTick bool) (dec PolicyDecision, deferBody bool, skip bool) {
	dec = PolicyDecision{ThinkID: adv.id, Proposal: adv.proposal}
	if s.LLM == nil || !ValidThinkID(adv.id) || !ValidLLMRecommendation(adv.proposal) {
		// Forged/corrupt advice cannot steer; leave it unconsumed and inert.
		dec.Proposal = sanitizePolicyProposal(adv.proposal)
		dec.Reason = PolicyReasonAbstained
		return dec, false, true
	}
	if s.TickCount > s.LLM.LastResultTick && s.TickCount-s.LLM.LastResultTick > PolicyMaxAgeTicks {
		dec.Reason = PolicyReasonStale
		return dec, false, false
	}
	confOK := !math.IsNaN(adv.confidence) && !math.IsInf(adv.confidence, 0) &&
		adv.confidence >= 0 && adv.confidence <= 1
	if adv.proposal != LLMRecommendationAbstain && (!confOK || adv.confidence < PolicyMinConfidence) {
		dec.Reason = PolicyReasonLowConfidence
		return dec, false, false
	}
	switch adv.proposal {
	case LLMRecommendationAbstain:
		dec.Reason = PolicyReasonAbstained
		return dec, false, false
	case LLMRecommendationNoticed:
		if s.PendingNotice == "" {
			dec.Reason = PolicyReasonNoPendingNotice
			return dec, false, false
		}
		dec.Applied = true
		dec.Action = LLMRecommendationNoticed
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case LLMRecommendationSelf:
		if s.PendingNotice != "" {
			dec.Reason = PolicyReasonNoticePending
			return dec, false, false
		}
		dec.Applied = true
		dec.Action = LLMRecommendationSelf
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case LLMRecommendationRest:
		dec.Applied = true
		dec.Action = LLMRecommendationRest
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case PolicyActionWait:
		dec.Applied = true
		dec.Action = PolicyActionWait
		dec.Reason = PolicyReasonOK
		return dec, false, false
	case LLMRecommendationMove, LLMRecommendationForage, LLMRecommendationEat:
		if !cfg.HabitatEnabled {
			dec.Reason = PolicyReasonHabitatDisabled
			return dec, false, false
		}
		if s.PendingNotice != "" || s.idlePastWindow(cfg) {
			// Deliberate cognitive action takes precedence over the body loop.
			dec.Reason = PolicyReasonBusy
			return dec, false, false
		}
		if !lastTick {
			// Body actions are decided only at the batch's last Tick; leave the
			// advice unconsumed for that Tick (or a later batch).
			return PolicyDecision{}, false, true
		}
		return dec, true, false
	default:
		dec.Reason = PolicyReasonAbstained
		return dec, false, false
	}
}

func sanitizePolicyProposal(v string) string {
	if ValidLLMRecommendation(v) {
		return v
	}
	return ""
}
