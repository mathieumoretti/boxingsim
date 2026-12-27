// Package availability defines the single, repo-wide predicate for whether a
// boxer can fight right now (MAT-191). It is pure: callers supply query-backed
// facts (upcoming fight), the predicate returns a stable reason code so every
// rejection can be explained in decision logs.
package availability

import "time"

// Reason codes for availability rejections. Values are stable: they appear in
// ai_decisions logs and API responses, so renaming one is a contract change.
type Reason string

const (
	ReasonRetired        Reason = "retired"
	ReasonForcedRest     Reason = "forced_rest"
	ReasonForcedRecovery Reason = "forced_recovery"
	ReasonUpcomingFight  Reason = "upcoming_fight"
	ReasonFatigued       Reason = "fatigued"
	ReasonUnhealthy      Reason = "unhealthy"
)

// Canonical condition thresholds. The service package re-exports these under
// its historical names (service.MinHealthThreshold, service.ExhaustionThreshold)
// so existing callers keep compiling; change them here only.
const (
	MinHealthThreshold  = 30.0 // health below this is unsafe to fight
	ExhaustionThreshold = 80.0 // fatigue at/above this forces rest
)

// Input is the boxer state the predicate evaluates. Time fields are game time;
// UpcomingFight is caller-supplied (a scheduled/in_progress fight at or after
// Now) because only the store knows it.
type Input struct {
	RetiredAt           *time.Time
	ForcedRestUntil     *time.Time
	ForcedRecoveryUntil *time.Time
	FatigueScore        float64
	Health              float64
	Now                 time.Time // current game time
	UpcomingFight       bool
}

// Check reports whether the boxer is available to fight and, if not, the first
// gating reason. Check order (first miss wins): retired, forced_rest,
// forced_recovery, upcoming_fight, fatigued, unhealthy. Time comparisons use
// After semantics: a rest/recovery deadline equal to Now is already over.
func Check(in Input) (bool, Reason) {
	if in.RetiredAt != nil {
		return false, ReasonRetired
	}
	if in.ForcedRestUntil != nil && in.ForcedRestUntil.After(in.Now) {
		return false, ReasonForcedRest
	}
	if in.ForcedRecoveryUntil != nil && in.ForcedRecoveryUntil.After(in.Now) {
		return false, ReasonForcedRecovery
	}
	if in.UpcomingFight {
		return false, ReasonUpcomingFight
	}
	if in.FatigueScore >= ExhaustionThreshold {
		return false, ReasonFatigued
	}
	if in.Health < MinHealthThreshold {
		return false, ReasonUnhealthy
	}
	return true, ""
}
