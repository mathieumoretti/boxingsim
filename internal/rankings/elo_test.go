package rankings

import (
	"math"
	"testing"
)

func TestEloScore_StandardUpdate(t *testing.T) {
	cfg := DefaultBlendConfig()
	cfg.InitialRating = 1500
	cfg.KFactor = 32

	// One fight between two boxers at equal ratings: expected score is 0.5
	// for both, so the winner gains K*(1-0.5) = 16 and ends at 1516.
	history := []FightResult{boxerWins(0, 2)}

	score := EloScore(history, 1, cfg)
	want := 1516.0
	if math.Abs(score-want) > 1e-9 {
		t.Errorf("expected post-fight rating %f, got %f", want, score)
	}
}

func TestEloScore_NoHistoryReturnsBaseline(t *testing.T) {
	cfg := DefaultBlendConfig()
	cfg.InitialRating = 1500

	score := EloScore(nil, 99, cfg)
	if score != 1500 {
		t.Errorf("expected baseline 1500 for boxer with no history, got %f", score)
	}
}

func TestEloScore_Draws(t *testing.T) {
	cfg := DefaultBlendConfig()
	cfg.InitialRating = 1500
	cfg.KFactor = 32

	// Two draws between equal-rated boxers: each fight both sides score 0.5,
	// expected is 0.5, so the update is 0 — ratings stay at baseline and finite.
	history := []FightResult{
		boxerDraws(0, 2),
		boxerDraws(1, 2),
	}

	score := EloScore(history, 1, cfg)
	if math.IsNaN(score) || math.IsInf(score, 0) {
		t.Fatalf("draw history produced non-finite score: %f", score)
	}
	if math.Abs(score-1500) > 1e-9 {
		t.Errorf("equal-rated draws should leave ratings at baseline, got %f", score)
	}

	// A draw between an underdog and a favorite moves the underdog's rating
	// toward expectation (up), staying finite. Underdog = boxer 1 at baseline,
	// favorite = boxer 2 who has already won twice (rating above baseline).
	history2 := []FightResult{
		{Boxer1ID: 2, Boxer2ID: 3, WinnerID: intPtr(2), Order: 0},
		{Boxer1ID: 2, Boxer2ID: 4, WinnerID: intPtr(2), Order: 1},
		{Boxer1ID: 1, Boxer2ID: 2, WinnerID: nil, Order: 2}, // draw vs stronger boxer
	}

	score2 := EloScore(history2, 1, cfg)
	if math.IsNaN(score2) || math.IsInf(score2, 0) {
		t.Fatalf("underdog draw produced non-finite score: %f", score2)
	}
	if score2 <= 1500 {
		t.Errorf("draw vs stronger opponent should raise underdog rating above baseline, got %f", score2)
	}
}
