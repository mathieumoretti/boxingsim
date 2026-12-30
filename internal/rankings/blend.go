package rankings

import "sort"

// BlendScore computes the recency-weighted linear blend score for a boxer:
// a weighted mix of their recent (windowed, decay-weighted) form and their
// lifetime career record. Both components are normalized to [0,1].
//
// Boxers with fewer than cfg.MinFights fights fall back to career-only
// scoring; boxers with no fights score 0. Pure and deterministic: the result
// depends only on history contents and Order values, not slice position.
func BlendScore(history []FightResult, boxerID int, cfg Config) float64 {
	mine := fightsFor(history, boxerID)
	if len(mine) == 0 {
		return 0
	}

	career := careerComponent(mine, boxerID)
	if len(mine) < cfg.MinFights {
		return career
	}

	recent := recentComponent(mine, boxerID, cfg)
	return cfg.RecentWeight*recent + cfg.CareerWeight*career
}

// fightsFor returns the boxer's fights sorted by Order ascending.
func fightsFor(history []FightResult, boxerID int) []FightResult {
	var mine []FightResult
	for _, f := range history {
		if f.Boxer1ID == boxerID || f.Boxer2ID == boxerID {
			mine = append(mine, f)
		}
	}
	sort.SliceStable(mine, func(i, j int) bool { return mine[i].Order < mine[j].Order })
	return mine
}

// points scores one fight from the boxer's perspective: win=2, draw=1, loss=0.
func points(f FightResult, boxerID int) float64 {
	if f.WinnerID == nil {
		return 1
	}
	if *f.WinnerID == boxerID {
		return 2
	}
	return 0
}

// careerComponent is total points over all fights, normalized by the maximum
// possible (2 per fight), yielding a value in [0,1]. Caller must pass >= 1 fight.
func careerComponent(mine []FightResult, boxerID int) float64 {
	total := 0.0
	for _, f := range mine {
		total += points(f, boxerID)
	}
	return total / (2 * float64(len(mine)))
}

// recentComponent applies geometric decay over the last cfg.Window fights
// (most recent first), normalized by the sum of weights actually applied.
func recentComponent(mine []FightResult, boxerID int, cfg Config) float64 {
	// mine is sorted oldest-first; take the last Window fights, newest first.
	start := max(len(mine)-cfg.Window, 0)
	windowed := mine[start:]

	weightedSum := 0.0
	weightTotal := 0.0
	for i := range windowed {
		f := windowed[len(windowed)-1-i] // stepsBack = i from most recent
		w := decayWeight(cfg.Decay, i)
		weightedSum += w * points(f, boxerID)
		weightTotal += w
	}
	if weightTotal == 0 {
		return 0
	}
	return weightedSum / (2 * weightTotal)
}

func decayWeight(decay float64, stepsBack int) float64 {
	w := 1.0
	for range stepsBack {
		w *= decay
	}
	return w
}
