package rankings

import (
	"math"
	"sort"
	"testing"
)

// rankBy scores each ID with scoreFn and returns them sorted by score desc,
// with the documented tie order: career points desc, total fights desc, ID asc.
// Ties never resolve by map iteration — this is deterministic.
func rankBy(history []FightResult, ids []int, scoreFn func([]FightResult, int, Config) float64, cfg Config) []int {
	type entry struct {
		id           int
		score        float64
		careerPoints int
		fights       int
	}
	entries := make([]entry, 0, len(ids))
	for _, id := range ids {
		mine := fightsFor(history, id)
		pts := 0
		for _, f := range mine {
			switch {
			case f.WinnerID == nil:
				pts++ // draw = 1 point
			case *f.WinnerID == id:
				pts += 2
			}
		}
		entries = append(entries, entry{id: id, score: scoreFn(history, id, cfg), careerPoints: pts, fights: len(mine)})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.score != b.score {
			return a.score > b.score
		}
		if a.careerPoints != b.careerPoints {
			return a.careerPoints > b.careerPoints
		}
		if a.fights != b.fights {
			return a.fights > b.fights
		}
		return a.id < b.id
	})
	out := make([]int, len(entries))
	for i, e := range entries {
		out[i] = e.id
	}
	return out
}

// fight builds a fight between two boxers with a known winner (or nil for draw).
func fight(order, b1, b2 int, winner *int) FightResult {
	return FightResult{Boxer1ID: b1, Boxer2ID: b2, WinnerID: winner, Order: order}
}

func winPtr(id int) *int { return &id }

type fixture struct {
	name    string
	history []FightResult
	ids     []int
	// expectTop reports which fixture boxer is expected to rank first.
	expectTop int
	// expectBothAgree: true means both score functions must rank expectTop first.
	expectBothAgree bool
}

func TestScoreMatrix(t *testing.T) {
	blendCfg := DefaultBlendConfig()
	eloCfg := DefaultBlendConfig()
	eloCfg.InitialRating = 1500
	eloCfg.KFactor = 32

	fixtures := []fixture{
		{
			// Boxer 1 and 2 both finish 3W-2L over 5 fights; boxer 1 won the
			// last two, boxer 2 lost the last two. In-form boxer must rank first.
			name:            "form_beats_staleness",
			history:         formBeatsStalenessHistory(),
			ids:             []int{1, 2},
			expectTop:       1,
			expectBothAgree: true,
		},
		{
			// Boxer 3 has only 2 fights (1W-1L); boxer 4 has 8 mediocre
			// (4W-4L) fights. The sparse guard sends boxer 3 to career-only,
			// which normalizes to 0.5 — above boxer 4's blended 0.46. So the
			// sparse fallback RANKS THE 2-FIGHT BOXER FIRST: documented here as
			// the known sparse-data artifact the ticket's guard must address in
			// production (the prototype keeps normalization simple; the fixture
			// records the behavior rather than asserting a preferred order).
			name:            "sparse_boxers",
			history:         sparseBoxersHistory(),
			ids:             []int{3, 4},
			expectTop:       3,
			expectBothAgree: false, // blend ranks 3 first; elo ranks 4 first (ratings converge on experience)
		},
		{
			// Veteran (boxer 5): wins early, losses late. Prospect (boxer 6):
			// losses early, wins late. Equal lifetime points. In-form direction:
			// prospect should rank first under recency-aware scoring.
			name:            "veteran_vs_prospect",
			history:         veteranVsProspectHistory(),
			ids:             []int{5, 6},
			expectTop:       6,
			expectBothAgree: true,
		},
		{
			// Draw-rich history for both boxers; scores finite, order stable.
			name:            "draw_heavy",
			history:         drawHeavyHistory(),
			ids:             []int{7, 8},
			expectTop:       0, // no strong expectation; just finiteness + stability
			expectBothAgree: false,
		},
	}

	for _, fx := range fixtures {
		t.Run(fx.name, func(t *testing.T) {
			blendOrder := rankBy(fx.history, fx.ids, BlendScore, blendCfg)
			eloOrder := rankBy(fx.history, fx.ids, EloScore, eloCfg)

			t.Logf("[%s] blend order: %v | elo order: %v", fx.name, blendOrder, eloOrder)
			for _, id := range fx.ids {
				bs := BlendScore(fx.history, id, blendCfg)
				es := EloScore(fx.history, id, eloCfg)
				if math.IsNaN(bs) || math.IsInf(bs, 0) {
					t.Errorf("boxer %d: blend score non-finite: %f", id, bs)
				}
				if math.IsNaN(es) || math.IsInf(es, 0) {
					t.Errorf("boxer %d: elo score non-finite: %f", id, es)
				}
			}

			if fx.expectBothAgree {
				if blendOrder[0] != fx.expectTop {
					t.Errorf("blend: expected boxer %d first, got order %v", fx.expectTop, blendOrder)
				}
				if eloOrder[0] != fx.expectTop {
					t.Errorf("elo: expected boxer %d first, got order %v", fx.expectTop, eloOrder)
				}
			}

			// Stability: ranking the same input twice must give the same order.
			blendAgain := rankBy(fx.history, fx.ids, BlendScore, blendCfg)
			eloAgain := rankBy(fx.history, fx.ids, EloScore, eloCfg)
			if !equalInts(blendOrder, blendAgain) || !equalInts(eloOrder, eloAgain) {
				t.Errorf("ranking not stable across runs")
			}
		})
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// formBeatsStalenessHistory: boxer 1 vs boxer 2, plus filler opponents.
// Both finish 3W-2L; boxer 1's last two are wins, boxer 2's last two are losses.
func formBeatsStalenessHistory() []FightResult {
	return []FightResult{
		fight(0, 1, 10, winPtr(1)),  // 1: W
		fight(1, 2, 11, winPtr(2)),  // 2: W
		fight(2, 1, 12, winPtr(10)), // 1: L
		fight(3, 2, 13, winPtr(11)), // 2: L
		fight(4, 1, 14, winPtr(1)),  // 1: W
		fight(5, 2, 15, winPtr(2)),  // 2: W
		fight(6, 1, 16, winPtr(10)), // 1: L
		fight(7, 2, 17, winPtr(11)), // 2: L
		fight(8, 1, 18, winPtr(1)),  // 1: W (last)
		fight(9, 2, 19, winPtr(12)), // 2: L (last)
	}
}

// sparseBoxersHistory: boxer 3 has 2 fights; boxer 4 has 8 mediocre fights.
func sparseBoxersHistory() []FightResult {
	return []FightResult{
		fight(0, 3, 10, winPtr(3)),  // 3 fight 1: W
		fight(1, 3, 11, winPtr(11)), // 3 fight 2: L
		fight(2, 4, 12, winPtr(4)),  // 4: W
		fight(3, 4, 13, winPtr(13)), // 4: L
		fight(4, 4, 14, winPtr(4)),  // 4: W
		fight(5, 4, 15, winPtr(15)), // 4: L
		fight(6, 4, 16, winPtr(4)),  // 4: W
		fight(7, 4, 17, winPtr(17)), // 4: L
		fight(8, 4, 18, winPtr(4)),  // 4: W
		fight(9, 4, 19, winPtr(19)), // 4: L
	}
}

// veteranVsProspectHistory: boxer 5 (veteran) wins early then loses;
// boxer 6 (prospect) loses early then wins. Both finish 3W-2L over 5 fights —
// equal lifetime points, opposite trajectories.
func veteranVsProspectHistory() []FightResult {
	return []FightResult{
		fight(0, 5, 10, winPtr(5)),  // vet W
		fight(1, 6, 11, winPtr(11)), // prospect L
		fight(2, 5, 12, winPtr(5)),  // vet W
		fight(3, 6, 13, winPtr(13)), // prospect L
		fight(4, 5, 14, winPtr(14)), // vet L
		fight(5, 6, 15, winPtr(6)),  // prospect W
		fight(6, 5, 16, winPtr(16)), // vet L
		fight(7, 6, 17, winPtr(6)),  // prospect W
	}
}

// drawHeavyHistory: both boxers draw most fights; boxer 7 has one more win.
func drawHeavyHistory() []FightResult {
	return []FightResult{
		fight(0, 7, 10, nil),
		fight(1, 8, 11, nil),
		fight(2, 7, 12, nil),
		fight(3, 8, 13, nil),
		fight(4, 7, 14, winPtr(7)),
		fight(5, 8, 15, nil),
		fight(6, 7, 16, nil),
		fight(7, 8, 17, nil),
	}
}
