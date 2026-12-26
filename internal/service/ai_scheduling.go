package service

import (
	"time"
)

// Skip reasons returned by AISchedulingService.Schedule (a skip is an
// expected, non-error outcome — mirrors MatchmakingService.Run).
const (
	SkipNotReady      = "not_ready"
	SkipConflict      = "conflict"
	SkipAlreadyBooked = "already_booked"
	SkipMinGap        = "min_gap"
	SkipMaxConcurrent = "max_concurrent"
	SkipCapReached    = "cap_reached"
)

// PacingInput is the pure decision input for the AI fight-scheduling pacing
// rules (MAT-190). All times are game time.
type PacingInput struct {
	MinGapDays        int
	MaxConcurrent     int
	MaxTotalScheduled int
	ScheduledTime     time.Time // the proposed fight time (game time)
	SubjectLastFight  time.Time // subject's most recent non-cancelled fight; zero if none
	OpponentLastFight time.Time // opponent's most recent; zero if none
	SubjectUpcoming   int       // subject's scheduled/in_progress fight count
	OpponentUpcoming  int
	TotalScheduled    int // world-wide scheduled fights
}

// PacingDecision applies the AI fight-scheduling pacing rules (MAT-190).
// It is pure and deterministic. It returns (ok, reason); reason is "" when ok
// and one of the Skip* reasons otherwise. Check order: min_gap, then
// max_concurrent, then cap — the first miss wins.
func PacingDecision(in PacingInput) (bool, string) {
	gap := time.Duration(in.MinGapDays) * 24 * time.Hour
	if !in.SubjectLastFight.IsZero() && in.ScheduledTime.Sub(in.SubjectLastFight) < gap {
		return false, SkipMinGap
	}
	if !in.OpponentLastFight.IsZero() && in.ScheduledTime.Sub(in.OpponentLastFight) < gap {
		return false, SkipMinGap
	}
	if in.SubjectUpcoming >= in.MaxConcurrent {
		return false, SkipMaxConcurrent
	}
	if in.OpponentUpcoming >= in.MaxConcurrent {
		return false, SkipMaxConcurrent
	}
	if in.TotalScheduled >= in.MaxTotalScheduled {
		return false, SkipCapReached
	}
	return true, ""
}
