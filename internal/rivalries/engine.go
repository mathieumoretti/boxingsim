// Package rivalries is the pure, deterministic rivalry rule engine for
// MAT-205: given the facts of one finished fight (and any existing rivalry
// row between the pair), it decides whether a rivalry forms, escalates,
// decays or expires — and at what intensity. No I/O, no clock, no RNG: same
// Input always returns the same Outcome (MAT-179 / ADR-010 determinism).
package rivalries

import "time"

// Version is the algorithm version of this engine; kept in sync with
// ai.VersionRivalries.
const Version = "1.0.0"

// Rule knobs (design doc §Design; tunable here, pinned by tests).
const (
	// CompetitiveAggression: a boxer counts as competitive when aggression is
	// at or above this trait rating (0-100 scale).
	CompetitiveAggression = 70.0
	// CompetitiveDisciplineAmbition: the alternative competitive predicate —
	// discipline AND ambition both at or above this rating.
	CompetitiveDisciplineAmbition = 70.0

	// MaxIntensity is the highest rivalry intensity (1-3 scale).
	MaxIntensity = 3
	// DecayAfterFights: an active rivalry decays once this many pair-fights
	// have passed since its last update, provided intensity > 1.
	DecayAfterFights = 4
	// ExpireAfterFights: an active rivalry expires outright once this many
	// pair-fights have passed without escalation, regardless of intensity.
	ExpireAfterFights = 8
)

// Outcome Kind values.
const (
	KindForm     = "form"
	KindEscalate = "escalate"
	KindDecay    = "decay"
	KindExpire   = "expire"
)

// Rule identifiers (forensics: the decision log carries the matched rule).
const (
	RuleCloseDecision   = "R1_close_decision"
	RuleHighStakes      = "R2_high_stakes"
	RuleCompetitiveLoss = "R3_competitive_loss"
	RuleRematch         = "R5_rematch"
	RuleDecay           = "R6_decay"
	RuleExpire          = "R7_expire"
)

// ExistingRivalry is the persisted rivalry state between the pair, as read by
// the service before evaluation. FightsSince counts completed fights between
// the pair since UpdatedGameAt (the service computes it from fight history).
type ExistingRivalry struct {
	Intensity     int
	State         string
	CreatedGameAt time.Time
	UpdatedGameAt time.Time
	FightsSince   int
}

// Input is the closed set of facts Evaluate depends on. WinnerID/LoserID are
// zero on a draw. The persona fields describe the LOSER (the issue's
// "persona trait (competitive) × outcome" rule evaluates the losing side).
type Input struct {
	Draw            bool
	WinnerID        int
	LoserID         int
	IsKnockout      bool
	CloseDecision   bool    // service-computed v1 proxy: non-KO, both health > 25
	BothRankedTop20 bool    // both pre-fight power-score ranks in (0, 20]
	LoserAggression float64 // loser persona traits (0-100)
	LoserDiscipline float64
	LoserAmbition   float64
	Rematch         bool             // true when this fight is between the pair (R5 candidate)
	Existing        *ExistingRivalry // nil when the pair has no rivalry row yet
}

// Outcome is the decision. Kind "" means no-op (no rule fired); Intensity is
// the target intensity for form/escalate/decay and 0 otherwise; Rule names
// the matched rule for the decision log.
type Outcome struct {
	Kind      string
	Intensity int
	Rule      string
}

// Evaluate applies the rule table (first match wins, priority order per the
// design doc): draw → no-op; then expiry before escalation/decay; R2 before
// R1 (higher intensity wins); R3 only when neither form rule fired.
func Evaluate(in Input) Outcome {
	if in.Draw {
		return Outcome{}
	}

	if ex := in.Existing; ex != nil {
		switch {
		case ex.State != "active":
			return Outcome{} // expired rivalries are inert
		case ex.FightsSince >= ExpireAfterFights:
			// Expiry wins over escalation and decay: a rivalry that has gone
			// this long without escalation lapses even if the pair meets
			// again (design doc §Design: "expire after N ... all rule-based").
			return Outcome{Kind: KindExpire, Rule: RuleExpire}
		case in.Rematch:
			target := min(ex.Intensity+1, MaxIntensity)
			return Outcome{Kind: KindEscalate, Intensity: target, Rule: RuleRematch}
		case ex.FightsSince >= DecayAfterFights && ex.Intensity > 1:
			return Outcome{Kind: KindDecay, Intensity: ex.Intensity - 1, Rule: RuleDecay}
		default:
			return Outcome{}
		}
	}

	// No existing rivalry: formation rules.
	if in.BothRankedTop20 && !in.IsKnockout {
		return Outcome{Kind: KindForm, Intensity: 3, Rule: RuleHighStakes}
	}
	if in.CloseDecision {
		return Outcome{Kind: KindForm, Intensity: 2, Rule: RuleCloseDecision}
	}
	if competitive(in.LoserAggression, in.LoserDiscipline, in.LoserAmbition) {
		// Competitive side lost a non-KO (decision or otherwise narrow) fight.
		return Outcome{Kind: KindForm, Intensity: 2, Rule: RuleCompetitiveLoss}
	}
	return Outcome{}
}

// competitive is the issue's "persona trait (competitive)" predicate:
// aggression at/above threshold, or discipline AND ambition both at/above it.
func competitive(aggression, discipline, ambition float64) bool {
	if aggression >= CompetitiveAggression {
		return true
	}
	return discipline >= CompetitiveDisciplineAmbition && ambition >= CompetitiveDisciplineAmbition
}
