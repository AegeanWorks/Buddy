package core

import "buddy/internal/hierarchy"

// Hierarchical life stage (C-tier hierarchical states): a composite tree rooted
// at "organism" with alive (awake/asleep) and terminal (halted/dead) states.
// Child transitions inherit parent rules (ordered, first match, nearest
// ancestor first) and composite targets enter their declared initial leaf.
const (
	StageOrganism       = "organism"
	StageAlive          = "alive"
	StageAwake          = "awake"
	StageAwakeExploring = "awake.exploring"
	StageAwakeAttending = "awake.attending"
	StageAsleep         = "asleep"
	StageAsleepResting  = "asleep.resting"
	StageAsleepDreaming = "asleep.dreaming"
	StageHalted         = "halted"
	StageHaltedWaiting  = "halted.waiting"
	StageDead           = "dead"
)

func stageSpec() hierarchy.Spec {
	return hierarchy.Spec{
		Root: StageOrganism,
		Parent: map[string]string{
			StageAlive:          StageOrganism,
			StageAwake:          StageAlive,
			StageAwakeExploring: StageAwake,
			StageAwakeAttending: StageAwake,
			StageAsleep:         StageAlive,
			StageAsleepResting:  StageAsleep,
			StageAsleepDreaming: StageAsleep,
			StageHalted:         StageOrganism,
			StageHaltedWaiting:  StageHalted,
			StageDead:           StageOrganism,
		},
		Initial: map[string]string{
			StageOrganism: StageAlive,
			StageAlive:    StageAwake,
			StageAwake:    StageAwakeExploring,
			StageAsleep:   StageAsleepResting,
			StageHalted:   StageHaltedWaiting,
		},
		Rules: []hierarchy.Rule{
			// Terminal transitions from the root ancestor match every live stage.
			{From: StageOrganism, Event: "Dead", To: StageDead},
			{From: StageOrganism, Event: "Halted", To: StageHalted},
			{From: StageOrganism, Event: "OutcomeUnknown", To: StageHalted},
			{From: StageHalted, Event: "Resume", To: StageAwake},
			{From: StageAwake, Event: "Committed", To: StageAwakeAttending},
			{From: StageAwakeAttending, Event: "EffectDone", To: StageAwakeExploring},
			{From: StageAwakeAttending, Event: "CommitmentKept", To: StageAwakeExploring},
			{From: StageAwakeAttending, Event: "CommitmentBroken", To: StageAwakeExploring},
			{From: StageAwake, Event: "Slept", To: StageAsleep},
			{From: StageAsleep, Event: "Wake", To: StageAwake},
			{From: StageAsleep, Event: "Dreamed", To: StageAsleepDreaming},
			{From: StageAsleepDreaming, Event: "Tick", To: StageAsleepResting},
		},
	}
}

var stageMachine = mustStageMachine()

func mustStageMachine() *hierarchy.Machine {
	m, err := hierarchy.New(stageSpec())
	if err != nil {
		panic("buddy: invalid stage hierarchy: " + err.Error())
	}
	return m
}

func initialStage() string { return stageMachine.Init() }

// StageValid reports whether s is a valid leaf in the life-stage hierarchy.
func StageValid(s string) bool { return stageMachine.Has(s) }

// advanceStage folds one event through the hierarchical stage machine, then
// reconciles the leaf with the flat Mode/Dead truth (so direct mode changes such
// as a Degraded rung-4 halt or a sensed caps halt still land in the right
// composite branch).
func (s *State) advanceStage(kind string) {
	if !stageMachine.Has(s.Stage) {
		s.Stage = initialStage()
	}
	if kind != "" {
		if next, ok := stageMachine.Next(s.Stage, kind); ok {
			s.Stage = next
		}
	}
	target := ""
	switch {
	case s.Dead:
		target = StageDead
	case s.Mode == ModeHalt:
		if !stageMachine.IsA(s.Stage, StageHalted) {
			target = StageHalted
		}
	case s.Mode == ModeAsleep:
		if !stageMachine.IsA(s.Stage, StageAsleep) {
			target = StageAsleep
		}
	case s.Mode == ModeAwake:
		if !stageMachine.IsA(s.Stage, StageAwake) {
			target = StageAwake
		}
	}
	if target != "" {
		s.Stage = stageMachine.Entry(target)
	}
}
