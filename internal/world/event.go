// Package world holds the domain model for the world event log (MAT-181,
// ADR-010 §6-7): the closed event taxonomy, the importance scale, and the
// pure, config-driven classification rules. It has no dependencies on the
// rest of the codebase so the rules stay unit-testable.
package world

import "time"

// EventType is the closed taxonomy of world events (ADR-010 §7).
type EventType string

const (
	EventFightResult      EventType = "fight_result"
	EventUpset            EventType = "upset"
	EventRankMovement     EventType = "rank_movement"
	EventRetirement       EventType = "retirement"
	EventGoalAchieved     EventType = "goal_achieved"
	EventRivalryFormed    EventType = "rivalry_formed"
	EventRivalryEscalated EventType = "rivalry_escalated"

	// EventGoalSetbackComeback is emitted when a bounded comeback goal fires
	// (MAT-198). The taxonomy CHECK was widened in migration 00025.
	EventGoalSetbackComeback EventType = "goal_setback_comeback"

	// EventCareerMilestone is emitted when a boxer crosses a career milestone
	// after a fight (MAT-199). The taxonomy CHECK was widened in migration
	// 00028.
	EventCareerMilestone EventType = "career_milestone"

	// EventRivalryExpired is emitted when an active rivalry lapses without a
	// rematch (MAT-205). The taxonomy CHECK was widened in migration 00029.
	EventRivalryExpired EventType = "rivalry_expired"
)

// validEventTypes lists the closed set; anything else is rejected.
var validEventTypes = map[EventType]bool{
	EventFightResult:      true,
	EventUpset:            true,
	EventRankMovement:     true,
	EventRetirement:       true,
	EventGoalAchieved:     true,
	EventRivalryFormed:    true,
	EventRivalryEscalated: true,

	EventGoalSetbackComeback: true, // MAT-198 (migration 00025 widened the CHECK)

	EventCareerMilestone: true, // MAT-199 (migration 00028 widened the CHECK)

	EventRivalryExpired: true, // MAT-205 (migration 00029 widened the CHECK)
}

// Valid reports whether t is one of the closed taxonomy members.
func (t EventType) Valid() bool { return validEventTypes[t] }

// Importance is the three-level scale (ADR-010 §6): 1 = minor (routine,
// always logged), 2 = major (KO, upset, milestone), 3 = world (headline).
type Importance int

const (
	ImportanceMinor Importance = 1
	ImportanceMajor Importance = 2
	ImportanceWorld Importance = 3
)

// Valid reports whether the importance is one of 1, 2, 3.
func (i Importance) Valid() bool { return i >= ImportanceMinor && i <= ImportanceWorld }

// Event is a world event as recorded by the world event service. Type and
// Importance are set (and validated) by the service; Data carries the
// small structured facts of the event (method, rank delta, streak, …).
type Event struct {
	Type       EventType
	Importance Importance
	ActorID    int
	TargetID   int
	FightID    int
	Data       map[string]any
	OccurredAt time.Time
}
