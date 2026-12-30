package rankings

import (
	"math"
	"testing"
)

func intPtr(v int) *int { return &v }

// boxerWins builds a fight where the given boxer won.
func boxerWins(order, loserID int) FightResult {
	return FightResult{Boxer1ID: 1, Boxer2ID: loserID, WinnerID: intPtr(1), Order: order}
}

// boxerLoses builds a fight where the given boxer lost.
func boxerLoses(order, winnerID int) FightResult {
	return FightResult{Boxer1ID: 1, Boxer2ID: winnerID, WinnerID: &winnerID, Order: order}
}

func boxerDraws(order, opponentID int) FightResult {
	return FightResult{Boxer1ID: 1, Boxer2ID: opponentID, WinnerID: nil, Order: order}
}

func TestBlendScore_FormBeatsStalenessEqualCareerPoints(t *testing.T) {
	// Two boxers with identical lifetime records (3W-2L each over their own
	// 5-fight histories), but boxer A won his last 2 while boxer B lost his
	// last 2. Each is scored from a separate history where he is Boxer1ID=1;
	// equal career points isolate the recency component as the differentiator.
	cfg := DefaultBlendConfig()

	historyA := []FightResult{
		boxerLoses(0, 10), // L
		boxerLoses(1, 11), // L
		boxerWins(2, 12),  // W
		boxerWins(3, 13),  // W
		boxerWins(4, 14),  // W  -> last two are wins (in form)
	}
	historyB := []FightResult{
		boxerWins(0, 20), // W
		boxerWins(1, 21), // W
		boxerWins(2, 22), // W
		boxerLoses(3, 23),
		boxerLoses(4, 24), // last two are losses (stale)
	}

	scoreA := BlendScore(historyA, 1, cfg)
	scoreB := BlendScore(historyB, 1, cfg)

	if scoreA <= scoreB {
		t.Errorf("expected in-form boxer to outrank stale boxer: A=%f B=%f", scoreA, scoreB)
	}
}

func TestBlendScore_SparseFallback(t *testing.T) {
	cfg := DefaultBlendConfig() // MinFights = 3

	// Boxer with only 2 fights (< MinFights) falls back to career-only:
	// same value as if RecentWeight were 0.
	history := []FightResult{
		boxerWins(0, 10),
		boxerLoses(1, 11),
	}
	sparse := BlendScore(history, 1, cfg)

	careerOnlyCfg := cfg
	careerOnlyCfg.RecentWeight = 0
	careerOnlyCfg.CareerWeight = 1
	careerOnly := BlendScore(history, 1, careerOnlyCfg)

	if sparse != careerOnly {
		t.Errorf("sparse boxer should get career-only score: got %f, want %f", sparse, careerOnly)
	}

	// Boxer with zero history scores 0 without panic.
	empty := BlendScore(nil, 1, cfg)
	if empty != 0 {
		t.Errorf("zero-history boxer should score 0, got %f", empty)
	}
}

func TestBlendScore_DrawsDoNotCrash(t *testing.T) {
	cfg := DefaultBlendConfig()

	history := []FightResult{
		boxerDraws(0, 10),
		boxerDraws(1, 11),
		boxerDraws(2, 12),
		boxerDraws(3, 13),
	}
	score := BlendScore(history, 1, cfg)

	if math.IsNaN(score) || math.IsInf(score, 0) {
		t.Errorf("all-draw history produced non-finite score: %f", score)
	}
}

func TestBlendScore_OrderFieldNotSlicePosition(t *testing.T) {
	cfg := DefaultBlendConfig()

	fights := []FightResult{
		boxerWins(0, 10),
		boxerLoses(1, 11),
		boxerWins(2, 12),
		boxerWins(3, 13),
		boxerLoses(4, 14),
	}

	// Same fights, reversed slice order, same Order values.
	reversed := make([]FightResult, len(fights))
	for i, f := range fights {
		reversed[len(fights)-1-i] = f
	}

	scoreOrdered := BlendScore(fights, 1, cfg)
	scoreReversed := BlendScore(reversed, 1, cfg)

	if scoreOrdered != scoreReversed {
		t.Errorf("score must depend on Order field, not slice position: %f vs %f", scoreOrdered, scoreReversed)
	}
}
