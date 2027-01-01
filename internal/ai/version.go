// Package ai is the shared, deterministic AI-decision foundation (MAT-179):
// a per-subsystem version registry, a seeded RNG, a reference Decide, and the
// DecisionRecord type. Follow-up AI subsystems (goals, development,
// matchmaking, retirement) build on this instead of reinventing it.
package ai

import "errors"

// Subsystem is the closed set of AI subsystems that make logged decisions.
type Subsystem string

// The closed set of AI subsystems (ADR-010).
const (
	SubsystemPersonaGeneration Subsystem = "persona_generation"
	SubsystemDevelopment       Subsystem = "development"
	SubsystemGoals             Subsystem = "goals"
	SubsystemDecisionScoring   Subsystem = "decision_scoring"
	SubsystemMatchmaking       Subsystem = "matchmaking"
	SubsystemCondition         Subsystem = "condition"
	SubsystemRetirement        Subsystem = "retirement"
	SubsystemFightExecution    Subsystem = "fight_execution" // MAT-194: AI fight execution in the worker
	SubsystemSetbacks          Subsystem = "setbacks"        // MAT-198: setback reactions + comeback gate
	SubsystemMilestones        Subsystem = "milestones"      // MAT-199: post-fight career milestone detection
	SubsystemRivalries         Subsystem = "rivalries"       // MAT-205: rivalry formation/escalation/decay
)

// One algorithm version per subsystem (semver). Bumping is a deliberate
// change that requires re-pinning golden/replay tests (ADR-010 §5.2).
const (
	VersionPersonaGeneration = "1.0.0"
	VersionDevelopment       = "1.0.0"
	VersionGoals             = "1.0.0"
	VersionDecisionScoring   = "1.0.0"
	VersionMatchmaking       = "1.0.0"
	VersionCondition         = "1.0.0"
	VersionRetirement        = "1.0.0"
	VersionFightExecution    = "1.0.0"
	VersionSetbacks          = "1.0.0"
	VersionMilestones        = "1.0.0"
	VersionRivalries         = "1.0.0"
)

// ErrUnknownSubsystem is returned when an operation references a subsystem
// outside the closed set.
var ErrUnknownSubsystem = errors.New("ai: unknown subsystem")

// Valid reports whether the subsystem is one of the closed set.
func (s Subsystem) Valid() bool {
	switch s {
	case SubsystemPersonaGeneration, SubsystemDevelopment, SubsystemGoals,
		SubsystemDecisionScoring, SubsystemMatchmaking, SubsystemCondition, SubsystemRetirement,
		SubsystemFightExecution, SubsystemSetbacks, SubsystemMilestones, SubsystemRivalries:
		return true
	default:
		return false
	}
}

// AllSubsystems returns the closed set of subsystems in declaration order.
func AllSubsystems() []Subsystem {
	return []Subsystem{
		SubsystemPersonaGeneration,
		SubsystemDevelopment,
		SubsystemGoals,
		SubsystemDecisionScoring,
		SubsystemMatchmaking,
		SubsystemCondition,
		SubsystemRetirement,
		SubsystemFightExecution,
		SubsystemSetbacks,
		SubsystemMilestones,
		SubsystemRivalries,
	}
}

// Version returns the algorithm version constant for the subsystem, or
// ErrUnknownSubsystem for a subsystem outside the closed set.
func Version(s Subsystem) (string, error) {
	switch s {
	case SubsystemPersonaGeneration:
		return VersionPersonaGeneration, nil
	case SubsystemDevelopment:
		return VersionDevelopment, nil
	case SubsystemGoals:
		return VersionGoals, nil
	case SubsystemDecisionScoring:
		return VersionDecisionScoring, nil
	case SubsystemMatchmaking:
		return VersionMatchmaking, nil
	case SubsystemCondition:
		return VersionCondition, nil
	case SubsystemRetirement:
		return VersionRetirement, nil
	case SubsystemFightExecution:
		return VersionFightExecution, nil
	case SubsystemSetbacks:
		return VersionSetbacks, nil
	case SubsystemMilestones:
		return VersionMilestones, nil
	case SubsystemRivalries:
		return VersionRivalries, nil
	default:
		return "", ErrUnknownSubsystem
	}
}
