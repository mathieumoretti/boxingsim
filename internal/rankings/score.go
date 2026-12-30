// Package rankings contains pure scoring functions for the v2 ranking system
// (MAT-201). Scores are deterministic: they depend only on fight history and
// configuration — no wall-clock time, no randomness, no I/O.
package rankings

// FightResult is one completed fight as seen by a scorer.
// WinnerID nil means a draw. Order is the deterministic fight-order index
// (game-time sequence); scorers must use Order, never slice position.
type FightResult struct {
	Boxer1ID int
	Boxer2ID int
	WinnerID *int
	Order    int
}

// Config holds scoring parameters. Blend fields are used by BlendScore;
// ELO fields (InitialRating, KFactor) are used by EloScore.
type Config struct {
	// RecentWeight is the weight of the recency-weighted recent component.
	RecentWeight float64
	// CareerWeight is the weight of the lifetime career component.
	CareerWeight float64
	// Window is the number of most-recent fights considered "recent".
	Window int
	// Decay is the geometric decay per step back from the most recent fight
	// (most recent weight = 1.0, next = Decay, then Decay^2, ...).
	Decay float64
	// MinFights is the minimum number of fights before the recency component
	// applies; fewer fights fall back to career-only scoring.
	MinFights int

	// InitialRating is the ELO baseline for boxers with no fight history.
	InitialRating float64
	// KFactor is the ELO update multiplier per fight.
	KFactor float64
}

// DefaultBlendConfig returns the prototype defaults for the linear blend:
// 70% recency-weighted recent form, 30% career record, over a 5-fight window
// with 0.8 geometric decay; boxers under 3 fights fall back to career-only.
func DefaultBlendConfig() Config {
	return Config{
		RecentWeight: 0.7,
		CareerWeight: 0.3,
		Window:       5,
		Decay:        0.8,
		MinFights:    3,
	}
}
