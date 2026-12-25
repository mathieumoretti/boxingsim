package domain

import "time"

// CareerStage classifies a boxer's position in their career progression.
//
// CareerStage is a string type so it can be embedded directly in API responses
// and persisted as-is; the string(...) form of a stage is its stable wire value
// (e.g. string(StageRookie) == "rookie").
type CareerStage string

// The five career stages, ordered from earliest to latest in a fighter's career.
const (
	StageRookie      CareerStage = "rookie"
	StageRising      CareerStage = "rising"
	StageContender   CareerStage = "contender"
	StageEstablished CareerStage = "established"
	StageVeteran     CareerStage = "veteran"
)

// StageClassifierVersion pins the exact rule set implemented by ClassifyStage.
//
// It is part of the simulation versioning contract (MAT-179): any change to the
// classification rules in ClassifyStage MUST bump this value so that previously
// stored classifications remain interpretable and replayable. Do not modify it
// for any other reason.
const StageClassifierVersion = "1.0.0"

// String returns the string representation of the stage (its stable wire value).
func (s CareerStage) String() string {
	return string(s)
}

// ClassifyStage returns the career stage for a boxer given their age, current
// level, and career totalFights.
//
// The rules are evaluated top to bottom and the first match wins; this ordering
// is the contract:
//
//  1. age >= 38                          -> veteran (oldest first)
//  2. age <= 21 && totalFights < 10      -> rookie (young and unproven)
//  3. level >= 20 && totalFights >= 40   -> established
//  4. level >= 10 || totalFights >= 25   -> rising
//  5. otherwise                          -> contender
//
// Note that rule 3 carries no age guard: a 21-year-old with 50 fights is not
// Rookie (they have fought 10+ times) but is classified as Established.
func ClassifyStage(age, level, totalFights int) CareerStage {
	if age >= 38 {
		return StageVeteran
	}
	if age <= 21 && totalFights < 10 {
		return StageRookie
	}
	if level >= 20 && totalFights >= 40 {
		return StageEstablished
	}
	if level >= 10 || totalFights >= 25 {
		return StageRising
	}
	return StageContender
}

// Valid reports whether s is one of the five recognized career stages.
// The empty string and any misspelled or upper-cased value are invalid.
func (s CareerStage) Valid() bool {
	switch s {
	case StageRookie, StageRising, StageContender, StageEstablished, StageVeteran:
		return true
	default:
		return false
	}
}

// AgeAt returns a boxer's age at time now, derived from the age recorded at
// asOf. It advances the recorded age by the whole number of years (using
// 365.25-day years) that have elapsed between asOf and now, then clamps the
// result to the valid range [0, 100].
//
// If now is at or before asOf, the original age is returned unchanged, so the
// result can never go negative.
func AgeAt(age int, asOf, now time.Time) int {
	if now.Sub(asOf) <= 0 {
		return age
	}
	elapsedYears := int(now.Sub(asOf) / (365.25 * 24 * time.Hour))
	result := age + elapsedYears
	if result < 0 {
		return 0
	}
	if result > 100 {
		return 100
	}
	return result
}
