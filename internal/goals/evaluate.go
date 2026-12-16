package goals

import (
	"github.com/mormm/boxing/internal/model"
)

// Evaluate classifies one active goal against the boxer's current snapshot
// (MAT-184). Order of checks (deterministic, documented):
//  1. non-active input → returned unchanged with an empty note (one-shot);
//  2. max-age: an active goal older than s.MaxAge is abandoned
//     (before per-type predicates, per the plan's rule order);
//  3. per-type achievement predicate; otherwise still active.
//
// The returned note is the deterministic resolution_note when the goal
// resolved (achieved/abandoned), empty otherwise.
func Evaluate(g model.Goal, s Snapshot) (model.GoalStatus, string) {
	if g.Status != model.GoalActive {
		return g.Status, ""
	}

	if !g.CreatedAt.IsZero() && !s.Now.IsZero() && s.MaxAge > 0 &&
		s.Now.AsTime().Sub(g.CreatedAt) > s.MaxAge {
		return model.GoalAbandoned, "expired: older than goal max age"
	}

	switch g.Type {
	case "rank_target":
		if target := intParam(g.Params["rank"]); target > 0 && s.Rank > 0 && s.Rank <= target {
			return model.GoalAchieved, "reached rank " + itoa(target)
		}

	case "record_target":
		if wins := intParam(g.Params["wins"]); wins > 0 && s.Wins >= wins {
			return model.GoalAchieved, "reached " + itoa(wins) + " wins"
		}
		if knocks := intParam(g.Params["knocks"]); knocks > 0 && s.Knockouts >= knocks {
			return model.GoalAchieved, "reached " + itoa(knocks) + " knockouts"
		}

	case "skill_target":
		if stat, ok := g.Params["stat"].(string); ok {
			value := floatParam(g.Params["value"])
			switch stat {
			case "strength":
				if s.Strength >= value {
					return model.GoalAchieved, "strength reached " + ftoa(value)
				}
			case "defense":
				if s.Defense >= value {
					return model.GoalAchieved, "defense reached " + ftoa(value)
				}
			case "agility":
				if s.Agility >= value {
					return model.GoalAchieved, "agility reached " + ftoa(value)
				}
			}
		}

	case "rival_challenge":
		if id := intParam(g.Params["boxer_id"]); id > 0 &&
			s.DefeatedBoxerID != nil && *s.DefeatedBoxerID == id {
			return model.GoalAchieved, "defeated rival boxer " + itoa(id)
		}

	case "win_streak_target":
		if streak := intParam(g.Params["streak"]); streak > 0 && s.ConsecutiveWins >= streak {
			return model.GoalAchieved, "won " + itoa(streak) + " in a row"
		}
	}

	return model.GoalActive, ""
}
