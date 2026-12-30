package rankings

import (
	"math"
	"sort"
)

// EloScore computes a boxer's ELO rating after processing their entire fight
// history in deterministic Order. Both boxers in each fight have their ratings
// updated in the same pass; unseen boxers start at cfg.InitialRating.
//
// Boxers with no fights get cfg.InitialRating (fixed baseline — user-approved
// call for MAT-201; deriving from strength/level would conflate scoring
// systems). Pure and deterministic: no time, no randomness.
func EloScore(history []FightResult, boxerID int, cfg Config) float64 {
	ratings := map[int]float64{}

	sorted := make([]FightResult, len(history))
	copy(sorted, history)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Order < sorted[j].Order })

	for _, f := range sorted {
		r1 := ratingOf(ratings, f.Boxer1ID, cfg)
		r2 := ratingOf(ratings, f.Boxer2ID, cfg)

		e1 := expectedScore(r1, r2)
		var s1 float64
		switch {
		case f.WinnerID == nil:
			s1 = 0.5 // draw
		case *f.WinnerID == f.Boxer1ID:
			s1 = 1
		default:
			s1 = 0
		}

		ratings[f.Boxer1ID] = r1 + cfg.KFactor*(s1-e1)
		ratings[f.Boxer2ID] = r2 + cfg.KFactor*((1-s1)-(1-e1))
	}

	if r, ok := ratings[boxerID]; ok {
		return r
	}
	return cfg.InitialRating
}

func ratingOf(ratings map[int]float64, id int, cfg Config) float64 {
	if r, ok := ratings[id]; ok {
		return r
	}
	return cfg.InitialRating
}

// expectedScore is the standard ELO expected-score formula.
func expectedScore(me, opponent float64) float64 {
	return 1 / (1 + math.Pow(10, (opponent-me)/400))
}
