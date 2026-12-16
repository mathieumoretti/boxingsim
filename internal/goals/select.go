package goals

import (
	"math"
	"sort"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/model"
)

// Select deterministically chooses 1..MaxActive goals for the boxer
// described by s (or nothing when MaxActive == 0). Goals are sorted by
// priority desc (tie-break: type name asc); CreatedAt is left zero so the
// caller can stamp it at persistence time. The seed makes the choice
// reproducible: same snapshot+seed ⇒ same goals.
func Select(s Snapshot) []model.Goal {
	if s.MaxActive <= 0 {
		return nil
	}
	rng := ai.NewRng(s.Seed)

	// Guard: the rival pool must never contain the boxer itself.
	pool := s.RivalPool[:0:0]
	for _, id := range s.RivalPool {
		if id != int(s.BoxerID) {
			pool = append(pool, id)
		}
	}

	candidates := make([]model.Goal, 0, 5)

	// rank_target: climb the rankings; ambition sets the ambition of the target.
	target := math.Max(1, float64(s.Rank-(5+int(s.Ambition/10))))
	if s.Rank == 0 {
		target = math.Max(1, float64(10-int(s.Potential/10)))
	}
	candidates = append(candidates, model.Goal{
		Type:     "rank_target",
		Params:   map[string]any{"criterion": "overall", "rank": int(target)},
		Priority: 0.5 + s.Ambition/100,
	})

	// record_target: pad the wins record by a margin driven by ambition.
	candidates = append(candidates, model.Goal{
		Type:     "record_target",
		Params:   map[string]any{"wins": s.Wins + 5 + int(s.Ambition/20)},
		Priority: 0.4 + s.Ambition/200,
	})

	// skill_target: grow the weakest measured attribute.
	stat, base := weakestStat(s)
	candidates = append(candidates, model.Goal{
		Type:     "skill_target",
		Params:   map[string]any{"stat": stat, "value": base + 10 + float64(int(s.Discipline/10))},
		Priority: 0.4 + s.Discipline/200,
	})

	// win_streak_target: ambition-weighted streak.
	candidates = append(candidates, model.Goal{
		Type:     "win_streak_target",
		Params:   map[string]any{"streak": 2 + int(s.Ambition/25)},
		Priority: 0.3 + s.Ambition/150,
	})

	// rival_challenge: aggression-driven; only when a rival pool exists.
	if len(pool) > 0 {
		idx := int(rng.Float64() * float64(len(pool)))
		candidates = append(candidates, model.Goal{
			Type:     "rival_challenge",
			Params:   map[string]any{"boxer_id": pool[idx]},
			Priority: 0.3 + s.Aggression/150,
		})
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Priority != candidates[j].Priority {
			return candidates[i].Priority > candidates[j].Priority
		}
		return candidates[i].Type < candidates[j].Type
	})

	// Pick a count in [MinActive, MaxActive] with the seeded rng.
	minActive := s.MinActive
	if minActive < 0 {
		minActive = 0
	}
	if minActive > s.MaxActive {
		minActive = s.MaxActive
	}
	span := s.MaxActive - minActive + 1
	if span < 1 {
		span = 1
	}
	n := minActive + int(rng.Float64()*float64(span))
	if n > len(candidates) {
		n = len(candidates)
	}
	return candidates[:n]
}

// weakestStat returns the name and value of the smallest of
// Strength/Defense/Agility; ties resolve to strength, then defense.
func weakestStat(s Snapshot) (string, float64) {
	stat, val := "strength", s.Strength
	if s.Defense < val {
		stat, val = "defense", s.Defense
	}
	if s.Agility < val {
		stat, val = "agility", s.Agility
	}
	return stat, val
}
