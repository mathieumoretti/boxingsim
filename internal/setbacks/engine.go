// Package setbacks is the pure, deterministic MAT-198 setback engine: it
// classifies one setback type for a just-lost fight and emits the additive
// reaction branches from the decision table. Like internal/retirement it is a
// pure decision function — same input, same outcome, no RNG, no I/O — so a
// service builds the Input from the world and applies the Outcome.
package setbacks

// Version is the algorithm version recorded on every setback decision (the
// closed-set constant lives in internal/ai; this local copy keeps the engine
// package independent until the registry entry lands).
const Version = "1.0.0"

// Setback types, classified first-match-wins per fight: upset > first_loss >
// streak_broken. A boxer suffers at most one setback type per fight.
const (
	TypeUpset        = "upset"
	TypeFirstLoss    = "first_loss"
	TypeStreakBroken = "streak_broken"
)

// Reaction branch ids (the decision table; spec §2). Branches are additive:
// several may fire for one fight even though the setback type is exclusive.
const (
	BranchGoalRevision   = "goal_revision"  // spec rows 1+5: abandon rank goals, build record
	BranchAvoidance      = "avoidance"      // spec rows 2+6: temporary high-risk opponent avoidance
	BranchTrainingNudge  = "training_nudge" // spec row 3: training emphasis shift (goal-re-selection fallback)
	BranchAcknowledgment = "acknowledgment" // spec row 4: logged acknowledgment, no effect
)

// streakBrokenMin is the consecutive-win streak whose loss counts as a broken
// unbeaten run.
const streakBrokenMin = 3

// Input is the closed set of world facts the setback decision depends on.
// All rank values are power-score ranks; 0 means unranked.
type Input struct {
	// Lost is false for a win or a draw — neither is a setback.
	Lost bool
	// WinnerPreRank / LoserPreRank are the fight's own stored pre-fight ranks
	// (the same data internal/fight uses for its upset event). Either being 0
	// (unranked) disqualifies the upset classification.
	WinnerPreRank int
	LoserPreRank  int
	// UpsetMinRankGap is the rank gap at which a loss becomes an upset
	// (world.ImportanceRules.UpsetMinRankGap; callers pass the default when 0).
	UpsetMinRankGap int
	// TotalLossesAfter is the boxer's career loss count AFTER this fight.
	TotalLossesAfter int
	// StreakBeforeFight is the consecutive-win streak before this fight.
	StreakBeforeFight int
	// Persona drives (0–100).
	Ambition   float64
	Caution    float64
	Discipline float64
}

// Reaction is one fired branch of the decision table.
type Reaction struct {
	Branch string
	// AvoidExtend is true only for the losses>=3 slide extension (spec row 6):
	// the service then sets the avoidance window to the extended length.
	AvoidExtend bool
}

// Outcome is the decision: at most one setback type, plus the additive list of
// reactions. Type is "" and Reactions empty (never nil) when no setback fired.
type Outcome struct {
	Type      string
	Reactions []Reaction
}

// Evaluate classifies the setback (first-match-wins on type) and emits every
// matching reaction branch in table order.
func Evaluate(in Input) Outcome {
	out := Outcome{Reactions: []Reaction{}}
	if !in.Lost {
		return out
	}

	gap := in.UpsetMinRankGap
	if gap <= 0 {
		gap = 3 // world.DefaultImportanceRules.UpsetMinRankGap, kept local (pure package)
	}
	// Same direction as internal/fight's EventUpset (fight.go): an upset is a
	// winner whose pre-rank is WORSE (bigger number) than the loser's by at
	// least the gap. WinnerPreRank: 6, LoserPreRank: 10 → not an upset.
	isUpset := in.WinnerPreRank > 0 && in.LoserPreRank > 0 &&
		in.WinnerPreRank-in.LoserPreRank >= gap

	var setback string
	switch {
	case isUpset:
		setback = TypeUpset
	case in.TotalLossesAfter == 1:
		setback = TypeFirstLoss
	case in.StreakBeforeFight >= streakBrokenMin:
		setback = TypeStreakBroken
	}
	if setback == "" {
		return out
	}
	out.Type = setback

	// Reaction branches, additive, in table order (spec §2 rows 1–6).
	switch {
	case isUpset && in.Ambition >= 60:
		out.Reactions = append(out.Reactions, Reaction{Branch: BranchGoalRevision})
	}
	avoidFired := false
	if isUpset && in.Caution >= 60 {
		out.Reactions = append(out.Reactions, Reaction{Branch: BranchAvoidance})
		avoidFired = true
	}
	if setback == TypeFirstLoss && in.Discipline < 40 {
		out.Reactions = append(out.Reactions, Reaction{Branch: BranchTrainingNudge})
	}
	if setback == TypeStreakBroken && in.Ambition >= 70 {
		out.Reactions = append(out.Reactions, Reaction{Branch: BranchAcknowledgment})
	}
	if setback == TypeStreakBroken && in.Ambition < 40 {
		out.Reactions = append(out.Reactions, Reaction{Branch: BranchGoalRevision})
	}
	if isUpset && in.TotalLossesAfter >= 3 {
		// Spec row 6 extends the avoidance window; when the base avoidance
		// branch did not fire (caution < 60) it fires here with the extension.
		if !avoidFired {
			out.Reactions = append(out.Reactions, Reaction{Branch: BranchAvoidance, AvoidExtend: true})
		} else {
			// Mark the existing avoidance reaction as extended (last one wins).
			for i := range out.Reactions {
				if out.Reactions[i].Branch == BranchAvoidance {
					out.Reactions[i].AvoidExtend = true
				}
			}
		}
	}
	return out
}
