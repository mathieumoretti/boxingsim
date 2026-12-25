// Package retirement is the deterministic MAT-187 retirement engine. It is a
// pure decision function — same input, same outcome, no RNG, no I/O — mirroring
// the internal/development engine. A service builds Input from the world and
// interprets the Outcome; this package knows nothing about the database.
package retirement

import (
	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
)

// Version is the algorithm version recorded on every retirement decision (the
// closed-set constant, so replay can pin behavior to a specific algorithm).
const Version = ai.VersionRetirement

// Retirement rules, in first-match-wins priority order. The returned Outcome
// carries the single rule that fired.
const (
	RuleGoal         = "goal"
	RuleAge          = "age"
	RuleBurnout      = "burnout"
	RuleLosingStreak = "losing_streak"
	RuleNone         = ""
)

// Input is the closed set of world facts the retirement decision depends on.
// Keeping it a plain value (no slices, no pointers to live state) is what
// makes Evaluate replayable and unit-testable without a database.
type Input struct {
	// Age is the boxer's age at the decision time (already game-time adjusted
	// via domain.AgeAt by the caller).
	Age int
	// Stage is the caller-classified career stage (drives the age threshold).
	Stage domain.CareerStage
	// Discipline and Ambition come from the boxer's persona.
	Discipline float64
	Ambition   float64
	// Health and FatigueScore are the boxer's current condition (burnout rule).
	Health       float64
	FatigueScore float64
	// ConsecutiveLosses is the number of the boxer's most recent consecutive
	// completed losses (a win or draw ends the streak).
	ConsecutiveLosses int
	// HasRetirementGoal is true when the boxer has an achieved goal of type
	// "retirement" — the dormant career-termination hook (MAT-184).
	HasRetirementGoal bool
}

// Outcome is the decision. Retire is false and Rule is RuleNone when no rule
// fired.
type Outcome struct {
	Retire bool
	Rule   string
}

// Evaluate decides whether the boxer retires and which rule fired. Rules are
// checked in priority order (goal > age > burnout > losing_streak) and the
// first match wins.
func Evaluate(in Input) Outcome {
	if in.HasRetirementGoal {
		return Outcome{Retire: true, Rule: RuleGoal}
	}
	if in.Age >= ageThreshold(in) {
		return Outcome{Retire: true, Rule: RuleAge}
	}
	if in.Health < 25 && in.FatigueScore > 80 && in.Discipline < 40 {
		return Outcome{Retire: true, Rule: RuleBurnout}
	}
	if in.ConsecutiveLosses >= minLosingStreak(in) {
		return Outcome{Retire: true, Rule: RuleLosingStreak}
	}
	return Outcome{Retire: false, Rule: RuleNone}
}

// ageThreshold is the retirement age ceiling: base 40, lowered to 38 once the
// boxer is a veteran, extended by ambition. A boxer retires at Age >= this.
func ageThreshold(in Input) int {
	base := 40
	if in.Stage == domain.StageVeteran {
		base = 38
	}
	return base + ambitionBonus(in.Ambition)
}

// minLosingStreak is the number of consecutive losses that ends a career: base
// 4, extended by ambition (ambitious boxers tolerate a longer skid).
func minLosingStreak(in Input) int {
	return 4 + ambitionBonus(in.Ambition)
}

// ambitionBonus maps ambition [0,100] to a 0..4 bonus in 25-point bands.
// Ambitious boxers retire later (higher age ceiling) and endure a longer
// losing streak.
func ambitionBonus(ambition float64) int {
	b := int(ambition / 25)
	if b > 4 {
		b = 4
	}
	return b
}
