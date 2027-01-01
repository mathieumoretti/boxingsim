package world

// ImportanceRules is the deterministic, tunable rule table (ADR-010 §7:
// "assigned by a rule table in config — deterministic, tunable, no RNG").
// Zero-valued fields fall back to the ADR defaults.
type ImportanceRules struct {
	// UpsetMinRankGap: a fight in which the lower-ranked boxer beats the
	// higher-ranked one by at least this many places is a major upset.
	UpsetMinRankGap int `mapstructure:"upset_min_rank_gap"`
	// RankMovementTopN: entering/leaving this top-N band is a major rank
	// movement (ADR: top 10).
	RankMovementTopN int `mapstructure:"rank_movement_top_n"`
	// WorldTopN: a rank-1 change / retirement from within this band is a
	// world-level event (ADR: top 3).
	WorldTopN int `mapstructure:"world_top_n"`
}

// DefaultImportanceRules is the ADR §7 rule table.
var DefaultImportanceRules = ImportanceRules{
	UpsetMinRankGap:  3,
	RankMovementTopN: 10,
	WorldTopN:        3,
}

// FightInput carries the facts Classify needs for a finished fight:
// pre/post power-score rank of the boxer the event is about, the rank gap
// between the two participants before the fight, and the fight method.
type FightInput struct {
	IsKnockout bool
	RankGap    int
	PreRank    int
	PostRank   int
}

// RankInput is the pre/post rank of a boxer for rank movements and
// retirements (0 means unranked).
type RankInput struct {
	PreRank  int
	PostRank int
}

// GoalInput is the facts for a resolved goal (reserved for the ADR §7
// goal-type table; today every achievement classifies minor).
type GoalInput struct{}

// Classify assigns the importance for a recorded event. It is pure and
// deterministic: same input and rules, same result.
func Classify(rules ImportanceRules, t EventType, in any) Importance {
	// Zero-valued rule fields fall back to the ADR defaults.
	if rules.UpsetMinRankGap == 0 {
		rules.UpsetMinRankGap = DefaultImportanceRules.UpsetMinRankGap
	}
	if rules.RankMovementTopN == 0 {
		rules.RankMovementTopN = DefaultImportanceRules.RankMovementTopN
	}
	if rules.WorldTopN == 0 {
		rules.WorldTopN = DefaultImportanceRules.WorldTopN
	}

	switch t {
	case EventFightResult:
		f, _ := in.(FightInput)
		if f.RankGap >= rules.UpsetMinRankGap {
			return ImportanceMajor // upset
		}
		return ImportanceMinor
	case EventUpset:
		return ImportanceMajor // an upset is by definition major
	case EventRankMovement:
		r, _ := in.(RankInput)
		if r.PreRank > 1 && r.PostRank == 1 {
			return ImportanceWorld // new #1 in the world
		}
		enterTop := r.PreRank > rules.RankMovementTopN && r.PostRank <= rules.RankMovementTopN
		exitTop := r.PreRank <= rules.RankMovementTopN && r.PostRank > rules.RankMovementTopN
		if enterTop || exitTop {
			return ImportanceMajor
		}
		return ImportanceMinor
	case EventRetirement:
		r, _ := in.(RankInput)
		if r.PreRank >= 1 && r.PreRank <= rules.WorldTopN {
			return ImportanceWorld
		}
		return ImportanceMajor // every retirement is at least major
	case EventGoalAchieved:
		return ImportanceMinor
	case EventRivalryFormed, EventRivalryEscalated, EventRivalryExpired:
		return ImportanceMajor // rivalry events are medium importance (MAT-205)
	case EventCareerMilestone:
		return ImportanceMajor // milestones are major by definition (MAT-199)
	default:
		return ImportanceMinor
	}
}
