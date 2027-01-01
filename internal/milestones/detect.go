// Package milestones detects career milestones crossed by a finished fight
// (MAT-199). Detect is pure and deterministic — the same inputs always yield
// the same milestone set in the same order — so replays are reproducible and
// the package is unit-testable without a database.
package milestones

// Version is the detector's algorithm version, recorded in the forensic
// decision log (ADR-010 §5.2). Bumping is a deliberate change that requires
// re-pinning golden/replay tests.
const Version = "1.0.0"

// StreakTarget is the win-streak length whose completion fires a milestone.
const StreakTarget = 3

// The closed set of milestone kinds (mirrors the boxer_milestones CHECK).
const (
	KindFirstWin           = "first_win"
	KindFirstKO            = "first_ko"
	KindStreak3            = "streak_3"
	KindLossToHigherRanked = "loss_to_higher_ranked"
)

// Input carries the facts about one participant around a finished fight. All
// counts are BEFORE the fight; byKO carries this fight's method.
type Input struct {
	WinsBefore        int // career wins before this fight
	LossesBefore      int // career losses before this fight
	Knockouts         int // career KO count before this fight
	RankGapToOpponent int // > 0 when the opponent was ranked higher pre-fight; 0 otherwise
	ConsecutiveWins   int // win streak INCLUDING this fight's result
}

// Milestone is one detected career milestone. Streak is set for streak kinds,
// zero otherwise.
type Milestone struct {
	Kind   string
	Streak int
}

// Detect returns the milestones crossed by this fight, in the fixed order
// first_win → first_ko → streak_N → loss_to_higher_ranked (deterministic for
// replays). It returns nil when no milestone was crossed. Draws pass
// draw=true and never fire a win or loss milestone regardless of the other
// flags.
func Detect(in Input, won bool, byKO bool, draw bool) []Milestone {
	out := make([]Milestone, 0, 4)

	switch {
	case draw:
		return nil
	case won:
		if in.WinsBefore == 0 {
			out = append(out, Milestone{Kind: KindFirstWin})
		}
		if byKO && in.Knockouts == 0 {
			out = append(out, Milestone{Kind: KindFirstKO})
		}
		if in.ConsecutiveWins == StreakTarget {
			out = append(out, Milestone{Kind: KindStreak3, Streak: StreakTarget})
		}
	case in.RankGapToOpponent > 0:
		out = append(out, Milestone{Kind: KindLossToHigherRanked})
	}

	if len(out) == 0 {
		return nil
	}
	return out
}
