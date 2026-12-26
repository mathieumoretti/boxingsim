package service

import (
	"testing"
	"time"
)

var (
	pacingScheduled = time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)
	// 20 days before the proposal — comfortably past a 14-day min gap.
	pacingOldFight = time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
)

// basePacing is an all-green input: prior fights 20d out, nobody upcoming,
// total far below the cap.
var basePacing = PacingInput{
	MinGapDays:        14,
	MaxConcurrent:     1,
	MaxTotalScheduled: 50,
	ScheduledTime:     pacingScheduled,
	SubjectLastFight:  pacingOldFight,
	OpponentLastFight: pacingOldFight,
}

func assertPacing(t *testing.T, in PacingInput, wantOK bool, wantReason string) {
	t.Helper()
	ok, reason := PacingDecision(in)
	if ok != wantOK || reason != wantReason {
		t.Fatalf("PacingDecision = (%v, %q), want (%v, %q)", ok, reason, wantOK, wantReason)
	}
}

func TestPacingDecision_Ok(t *testing.T) {
	in := basePacing
	assertPacing(t, in, true, "")
}

func TestPacingDecision_MarginBoundary(t *testing.T) {
	// Exactly MinGapDays (14) before the proposal is allowed (>=, not >).
	exact := basePacing
	exact.SubjectLastFight = time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC) // 14d before Dec 26
	assertPacing(t, exact, true, "")

	// One day short (13d) is a skip.
	under := basePacing
	under.SubjectLastFight = time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC) // 13d before Dec 26
	assertPacing(t, under, false, "min_gap")
}

func TestPacingDecision_SubjectMinGap(t *testing.T) {
	in := basePacing
	in.SubjectLastFight = pacingScheduled.Add(-3 * 24 * time.Hour)
	assertPacing(t, in, false, "min_gap")
}

func TestPacingDecision_OpponentMinGap(t *testing.T) {
	in := basePacing
	in.OpponentLastFight = pacingScheduled.Add(-3 * 24 * time.Hour)
	assertPacing(t, in, false, "min_gap")
}

func TestPacingDecision_MaxConcurrent(t *testing.T) {
	subject := basePacing
	subject.SubjectUpcoming = basePacing.MaxConcurrent
	assertPacing(t, subject, false, "max_concurrent")

	opponent := basePacing
	opponent.OpponentUpcoming = basePacing.MaxConcurrent
	assertPacing(t, opponent, false, "max_concurrent")
}

func TestPacingDecision_Cap(t *testing.T) {
	in := basePacing
	in.TotalScheduled = basePacing.MaxTotalScheduled
	assertPacing(t, in, false, "cap_reached")
}

func TestPacingDecision_Orderness(t *testing.T) {
	// All three violated → min_gap wins (checked first).
	in := basePacing
	in.SubjectLastFight = pacingScheduled.Add(-1 * 24 * time.Hour)
	in.SubjectUpcoming = basePacing.MaxConcurrent
	in.TotalScheduled = basePacing.MaxTotalScheduled
	assertPacing(t, in, false, "min_gap")
}

func TestPacingDecision_NoPriorFight(t *testing.T) {
	in := basePacing
	in.SubjectLastFight = time.Time{}
	in.OpponentLastFight = time.Time{}
	assertPacing(t, in, true, "")
}
