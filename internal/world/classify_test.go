package world

import "testing"

func TestClassify_FightResult(t *testing.T) {
	if got := Classify(ImportanceRules{}, EventFightResult, FightInput{IsKnockout: true, RankGap: 1, PreRank: 50, PostRank: 49}); got != ImportanceMinor {
		t.Errorf("routine KO: got %v, want %v", got, ImportanceMinor)
	}
	if got := Classify(ImportanceRules{}, EventFightResult, FightInput{IsKnockout: false, RankGap: 3, PreRank: 5, PostRank: 6}); got != ImportanceMajor {
		t.Errorf("upset (gap 3): got %v, want %v", got, ImportanceMajor)
	}
}

func TestClassify_FightResult_MovesWithRuleTable(t *testing.T) {
	rules := ImportanceRules{UpsetMinRankGap: 5}
	if got := Classify(rules, EventFightResult, FightInput{RankGap: 4}); got != ImportanceMinor {
		t.Errorf("gap below threshold: got %v, want %v", got, ImportanceMinor)
	}
	if got := Classify(rules, EventFightResult, FightInput{RankGap: 5}); got != ImportanceMajor {
		t.Errorf("gap at threshold: got %v, want %v", got, ImportanceMajor)
	}
}

func TestClassify_RankMovement(t *testing.T) {
	if got := Classify(ImportanceRules{}, EventRankMovement, RankInput{PreRank: 11, PostRank: 10}); got != ImportanceMajor {
		t.Errorf("top-10 entry: got %v, want %v", got, ImportanceMajor)
	}
	if got := Classify(ImportanceRules{}, EventRankMovement, RankInput{PreRank: 10, PostRank: 11}); got != ImportanceMajor {
		t.Errorf("top-10 exit: got %v, want %v", got, ImportanceMajor)
	}
	if got := Classify(ImportanceRules{}, EventRankMovement, RankInput{PreRank: 2, PostRank: 1}); got != ImportanceWorld {
		t.Errorf("new #1: got %v, want %v", got, ImportanceWorld)
	}
	if got := Classify(ImportanceRules{}, EventRankMovement, RankInput{PreRank: 5, PostRank: 3}); got != ImportanceMinor {
		t.Errorf("mid-pack move: got %v, want %v", got, ImportanceMinor)
	}
}

func TestClassify_Retirement(t *testing.T) {
	if got := Classify(ImportanceRules{}, EventRetirement, RankInput{PreRank: 20}); got != ImportanceMajor {
		t.Errorf("rank 20 retirement: got %v, want %v", got, ImportanceMajor)
	}
	if got := Classify(ImportanceRules{}, EventRetirement, RankInput{PreRank: 3}); got != ImportanceWorld {
		t.Errorf("top-3 retirement: got %v, want %v", got, ImportanceWorld)
	}
}

func TestClassify_GoalAchieved(t *testing.T) {
	if got := Classify(ImportanceRules{}, EventGoalAchieved, GoalInput{}); got != ImportanceMinor {
		t.Errorf("goal achieved: got %v, want %v", got, ImportanceMinor)
	}
}

func TestClassify_Rivalry(t *testing.T) {
	// MAT-205: rivalry events are medium (major) importance per the issue.
	if got := Classify(ImportanceRules{}, EventRivalryFormed, RankInput{PreRank: 2}); got != ImportanceMajor {
		t.Errorf("rivalry formed: got %v, want %v", got, ImportanceMajor)
	}
	if got := Classify(ImportanceRules{}, EventRivalryEscalated, RankInput{PreRank: 2}); got != ImportanceMajor {
		t.Errorf("rivalry escalated: got %v, want %v", got, ImportanceMajor)
	}
	if got := Classify(ImportanceRules{}, EventRivalryExpired, nil); got != ImportanceMajor {
		t.Errorf("rivalry expired: got %v, want %v", got, ImportanceMajor)
	}
}

func TestClassify_CareerMilestone(t *testing.T) {
	// Milestones are major by definition — no rule-table knob (MAT-199).
	if got := Classify(ImportanceRules{}, EventCareerMilestone, nil); got != ImportanceMajor {
		t.Errorf("career milestone: got %v, want %v", got, ImportanceMajor)
	}
}

func TestEventTypeValid(t *testing.T) {
	for _, e := range []EventType{EventFightResult, EventUpset, EventRankMovement, EventRetirement, EventGoalAchieved, EventRivalryFormed, EventRivalryEscalated, EventGoalSetbackComeback, EventCareerMilestone, EventRivalryExpired} {
		if !e.Valid() {
			t.Errorf("%s must be valid", e)
		}
	}
	if EventType("bogus").Valid() {
		t.Error("bogus type must be invalid")
	}
	if !Importance(1).Valid() || !Importance(3).Valid() {
		t.Error("importance 1 and 3 must be valid")
	}
	if Importance(0).Valid() || Importance(4).Valid() {
		t.Error("importance 0 and 4 must be invalid")
	}
}
