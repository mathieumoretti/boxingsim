package goals

import (
	"strings"
	"testing"
	"time"

	"github.com/mormm/boxing/internal/model"
)

func evalSnapshot(rank int, wins, knocks, consWins int, strength, defense, agility float64) Snapshot {
	s := baseSnapshot()
	s.Rank = rank
	s.Wins = wins
	s.Knockouts = knocks
	s.ConsecutiveWins = consWins
	s.Strength = strength
	s.Defense = defense
	s.Agility = agility
	s.DefeatedBoxerID = nil
	return s
}

func activeGoal(typ string, params map[string]any) model.Goal {
	return model.Goal{Type: typ, Params: params, Status: model.GoalActive}
}

func TestEvaluate_RankTarget(t *testing.T) {
	g := activeGoal("rank_target", map[string]any{"criterion": "overall", "rank": 10})

	st, _ := Evaluate(g, evalSnapshot(12, 0, 0, 0, 0, 0, 0))
	if st != model.GoalActive {
		t.Fatalf("Rank 12 vs target 10: got %s, want active", st)
	}
	st, _ = Evaluate(g, evalSnapshot(9, 0, 0, 0, 0, 0, 0))
	if st != model.GoalAchieved {
		t.Fatalf("Rank 9 vs target 10: got %s, want achieved", st)
	}
	// Unranked (0) never achieves a rank target.
	st, _ = Evaluate(g, evalSnapshot(0, 0, 0, 0, 0, 0, 0))
	if st != model.GoalActive {
		t.Fatalf("Rank 0 vs target 10: got %s, want active", st)
	}
}

func TestEvaluate_RecordTarget(t *testing.T) {
	wins := activeGoal("record_target", map[string]any{"wins": 20})
	if st, _ := Evaluate(wins, evalSnapshot(0, 19, 0, 0, 0, 0, 0)); st != model.GoalActive {
		t.Fatalf("Wins 19 vs target 20: got %s, want active", st)
	}
	if st, _ := Evaluate(wins, evalSnapshot(0, 20, 0, 0, 0, 0, 0)); st != model.GoalAchieved {
		t.Fatalf("Wins 20 vs target 20: got %s, want achieved", st)
	}

	knocks := activeGoal("record_target", map[string]any{"knocks": 5})
	if st, _ := Evaluate(knocks, evalSnapshot(0, 0, 4, 0, 0, 0, 0)); st != model.GoalActive {
		t.Fatalf("Knocks 4 vs target 5: got %s, want active", st)
	}
	if st, _ := Evaluate(knocks, evalSnapshot(0, 0, 5, 0, 0, 0, 0)); st != model.GoalAchieved {
		t.Fatalf("Knocks 5 vs target 5: got %s, want achieved", st)
	}
}

func TestEvaluate_SkillTarget(t *testing.T) {
	g := activeGoal("skill_target", map[string]any{"stat": "strength", "value": 80})
	if st, _ := Evaluate(g, evalSnapshot(0, 0, 0, 0, 79, 80, 80)); st != model.GoalActive {
		t.Fatalf("Strength 79 vs target 80: got %s, want active", st)
	}
	if st, _ := Evaluate(g, evalSnapshot(0, 0, 0, 0, 80, 70, 70)); st != model.GoalAchieved {
		t.Fatalf("Strength 80 vs target 80: got %s, want achieved", st)
	}
	if st, _ := Evaluate(g, evalSnapshot(0, 0, 0, 0, 81, 70, 70)); st != model.GoalAchieved {
		t.Fatalf("Strength 81 vs target 80: got %s, want achieved", st)
	}
}

func TestEvaluate_RivalChallenge(t *testing.T) {
	g := activeGoal("rival_challenge", map[string]any{"boxer_id": 42})
	if st, _ := Evaluate(g, evalSnapshot(0, 0, 0, 0, 0, 0, 0)); st != model.GoalActive {
		t.Fatalf("no defeat yet: got %s, want active", st)
	}
	other := 99
	s := evalSnapshot(0, 0, 0, 0, 0, 0, 0)
	s.DefeatedBoxerID = &other
	if st, _ := Evaluate(g, s); st != model.GoalActive {
		t.Fatalf("defeated someone else: got %s, want active", st)
	}
	rival := 42
	s.DefeatedBoxerID = &rival
	if st, _ := Evaluate(g, s); st != model.GoalAchieved {
		t.Fatalf("defeated the rival: got %s, want achieved", st)
	}
}

func TestEvaluate_WinStreakTarget(t *testing.T) {
	g := activeGoal("win_streak_target", map[string]any{"streak": 3})
	if st, _ := Evaluate(g, evalSnapshot(0, 0, 0, 2, 0, 0, 0)); st != model.GoalActive {
		t.Fatalf("streak 2 vs target 3: got %s, want active", st)
	}
	if st, _ := Evaluate(g, evalSnapshot(0, 0, 0, 3, 0, 0, 0)); st != model.GoalAchieved {
		t.Fatalf("streak 3 vs target 3: got %s, want achieved", st)
	}
}

func TestEvaluate_MaxAgeAbandonment(t *testing.T) {
	s := baseSnapshot()
	g := activeGoal("rank_target", map[string]any{"criterion": "overall", "rank": 5})
	g.CreatedAt = s.Now.AsTime().Add(-31 * 24 * time.Hour)

	st, note := Evaluate(g, s)
	if st != model.GoalAbandoned {
		t.Fatalf("31-day-old goal (max 30d): got %s, want abandoned", st)
	}
	if !strings.Contains(note, "expired") {
		t.Fatalf("note %q, want it to mention expiry", note)
	}

	// Plan ordering: max-age is checked before per-type predicates, so an
	// expired active goal is abandoned even if it already met its target
	// (Rank 3 beats target 5 — still abandoned, per the plan's rule order).
	g2 := activeGoal("rank_target", map[string]any{"criterion": "overall", "rank": 5})
	g2.CreatedAt = s.Now.AsTime().Add(-31 * 24 * time.Hour)
	s2 := baseSnapshot()
	s2.Rank = 3
	st, _ = Evaluate(g2, s2)
	if st != model.GoalAbandoned {
		t.Fatalf("achieved + expired: got %s, want abandoned (max-age checked first)", st)
	}

	// Zero CreatedAt skips the max-age check.
	g3 := activeGoal("rank_target", map[string]any{"criterion": "overall", "rank": 10})
	s3 := baseSnapshot()
	s3.Rank = 15
	if st, _ := Evaluate(g3, s3); st != model.GoalActive {
		t.Fatalf("zero CreatedAt: got %s, want active", st)
	}
}

func TestEvaluate_OneShotResolvedInput(t *testing.T) {
	g := activeGoal("rank_target", map[string]any{"criterion": "overall", "rank": 10})
	g.Status = model.GoalAchieved
	s := baseSnapshot()
	s.Rank = 15
	st, note := Evaluate(g, s)
	if st != model.GoalAchieved {
		t.Fatalf("already-achieved input: got %s, want achieved unchanged", st)
	}
	if note != "" {
		t.Fatalf("already-resolved input must return empty note, got %q", note)
	}
}
