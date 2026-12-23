// Package condition is the pure, deterministic AI train/rest/idle decision
// engine for MAT-186 (autonomous condition management). It decides what an AI
// boxer should do next — train, rest, or idle — from a snapshot of its
// condition (fatigue, energy, health), its persona traits, and its situation
// (upcoming fight, goals, available training types).
//
// The engine is pure: no I/O, no wall-clock, no DB access. Given the same
// Input it always returns the same Plan (MAT-179 / ADR-010 determinism). The
// only randomness is the training-type choice, and it is derived from
// in.Seed, so a gated outcome (forced state, near-fight, forced rest) is
// seed-independent.
package condition

import (
	"github.com/mormm/boxing/internal/ai"
)

// Version is the algorithm version of this engine (semver, ADR-010 §5.2).
const Version = ai.VersionCondition

// ExhaustionThreshold is the fatigue score at/above which the AI must rest.
// It mirrors service.ExhaustionThreshold; it is kept in the pure package to
// avoid importing internal/service (engines stay dependency-free).
const ExhaustionThreshold = 80.0

// Action is the decision the engine emits for one condition tick.
type Action int

const (
	// ActionIdle means "do nothing this tick" — no training, no scheduled rest.
	ActionIdle Action = iota
	// ActionTrain means "schedule a training session of TrainHours of the
	// chosen TrainingTypeID".
	ActionTrain
	// ActionRest means "schedule a rest period of RestHours".
	ActionRest
)

// Plan is the engine's output for one condition tick.
type Plan struct {
	Action         Action
	TrainingTypeID int
	TrainHours     float64
	RestHours      int
}

// Input is the full condition snapshot the engine decides from. It is a plain
// value type (comparable, no pointers) so it is easy to log and replay
// (ADR-010). UpcomingFightHours is the hours to the boxer's next fight; a
// negative value means there is no upcoming fight.
type Input struct {
	Discipline          float64
	Caution             float64
	Ambition            float64
	Aggression          float64
	Health              float64
	Energy              float64
	Fatigue             float64
	OnForcedRest        bool
	OnForcedRecovery    bool
	UpcomingFightHours  float64
	GoalsRewardTraining bool
	TrainingTypes       []int
	MaxTrainHours       float64
	MinRestHours        int
	MaxRestHours        int
	TrainEnergyFloor    float64
	FightLeadHours      float64
	Seed                int64
}

// Evaluate decides the next action for an AI boxer from its condition
// snapshot. It is pure and deterministic (see package doc).
func Evaluate(in Input) Plan {
	// Gate 1: a boxer already in a forced state never decides for itself.
	if in.OnForcedRest || in.OnForcedRecovery {
		return Plan{Action: ActionIdle}
	}

	// Near-fight window: the AI holds back on training but may still rest if
	// it is fatigued (a light rest before a bout).
	nearFight := in.UpcomingFightHours >= 0 && in.UpcomingFightHours < in.FightLeadHours

	// Rest trigger: exhausted or low on energy. This is a forced outcome and
	// is seed-independent.
	needRest := in.Fatigue >= ExhaustionThreshold || in.Energy < in.TrainEnergyFloor
	if needRest {
		return Plan{Action: ActionRest, RestHours: restHours(in)}
	}

	// Train: eligible, has a training type, enough energy, and not inside the
	// fight lead window.
	if !nearFight && len(in.TrainingTypes) > 0 && in.Energy >= in.TrainEnergyFloor {
		return Plan{
			Action:         ActionTrain,
			TrainingTypeID: pickType(in),
			TrainHours:     trainHours(in),
		}
	}

	// Otherwise (nothing to do, or inside the fight lead window) idle.
	return Plan{Action: ActionIdle}
}

// pickType selects a training type from in.TrainingTypes. It is deterministic
// for a given Seed; the seeded RNG is the only source of variation (ADR-010:
// random choice, logged decision, no hidden state).
func pickType(in Input) int {
	if len(in.TrainingTypes) <= 1 {
		return first(in.TrainingTypes)
	}
	return in.TrainingTypes[ai.NewRng(in.Seed).Pick(len(in.TrainingTypes))]
}

// trainHours scales training duration from Discipline (primary) and Ambition
// (secondary), nudged up when goals reward training, and bounds it to
// (0, MaxTrainHours]. It is monotonic non-decreasing in Discipline.
func trainHours(in Input) float64 {
	base := clamp01(in.Discipline/100.0)*0.5 + clamp01(in.Ambition/100.0)*0.2
	frac := 0.3 + base
	if in.GoalsRewardTraining {
		frac += 0.05
	}
	hours := in.MaxTrainHours * frac
	if hours > in.MaxTrainHours {
		hours = in.MaxTrainHours
	}
	if hours <= 0 {
		hours = in.MaxTrainHours * 0.3
	}
	return hours
}

// restHours scales rest duration from Caution (primary) and Fatigue
// (secondary), bounded to [MinRestHours, MaxRestHours]. It is monotonic
// non-decreasing in Caution.
func restHours(in Input) int {
	frac := 0.3 + clamp01(in.Caution/100.0)*0.5 + clamp01(in.Fatigue/100.0)*0.2
	frac = clamp01(frac)
	hours := in.MinRestHours + int(float64(in.MaxRestHours-in.MinRestHours)*frac)
	if hours < in.MinRestHours {
		hours = in.MinRestHours
	}
	if hours > in.MaxRestHours {
		hours = in.MaxRestHours
	}
	return hours
}

func first(ids []int) int {
	if len(ids) == 0 {
		return 0
	}
	return ids[0]
}

// clamp01 clamps x to [0,1].
func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}
