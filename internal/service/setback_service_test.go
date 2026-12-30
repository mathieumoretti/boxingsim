package service

import (
	"math"
	"testing"

	"github.com/mormm/boxing/internal/model"
)

// buildBuildRecordGoals is the hand-built "build record" replacement set for
// goal-revision setbacks (MAT-198): same formulas as goals.Select, extracted
// here without touching the pure engine.

func TestBuildBuildRecordGoals_Formalulas(t *testing.T) {
	got := buildBuildRecordGoals(12, 70, 65, 60, 55, 50) // ambition 50 -> record 17; discipline 55 -> skill base+10+5
	if len(got) != 2 {
		t.Fatalf("want 2 goals, got %d", len(got))
	}

	var rec, skill *model.Goal
	for i := range got {
		switch got[i].Type {
		case "record_target":
			rec = &got[i]
		case "skill_target":
			skill = &got[i]
		}
	}
	if rec == nil || skill == nil {
		t.Fatalf("want record_target + skill_target, got %+v", got)
	}

	var ambition float64 = 50                // untyped constants would constant-fold to non-int truncation errors
	wantRecWins := 12 + 5 + int(ambition/20) // wins + 5 + ambition/20
	if rec.Params["wins"] != wantRecWins {
		t.Errorf("record_target wins = %v, want %d", rec.Params["wins"], wantRecWins)
	}
	wantRecPriority := 0.4 + 50.0/200
	if math.Abs(rec.Priority-wantRecPriority) > 1e-9 {
		t.Errorf("record_target priority = %v, want %v", rec.Priority, wantRecPriority)
	}

	// Weakest stat with discipline 55: value = 60 + 10 + 5 = 75 (agility is weakest at 60).
	if skill.Params["stat"] != "agility" {
		t.Errorf("skill_target stat = %v, want agility", skill.Params["stat"])
	}
	var discipline float64 = 55
	wantVal := 70.0 + float64(int(discipline/10)) // weakest stat value + 10 + discipline/10 = 75
	if got := skill.Params["value"].(float64); math.Abs(got-wantVal) > 1e-9 {
		t.Errorf("skill_target value = %v, want %v", got, wantVal)
	}
	wantSkillPriority := 0.4 + 55.0/200
	if math.Abs(skill.Priority-wantSkillPriority) > 1e-9 {
		t.Errorf("skill_target priority = %v, want %v", skill.Priority, wantSkillPriority)
	}
}

func TestBuildBuildRecordGoals_WeakestStatTieBreak(t *testing.T) {
	// All three stats equal: tie resolves strength > defense > agility.
	got := buildBuildRecordGoals(5, 65, 65, 65, 40, 30)
	var skill *model.Goal
	for i := range got {
		if got[i].Type == "skill_target" {
			skill = &got[i]
		}
	}
	if skill == nil {
		t.Fatal("no skill_target goal")
	}
	if skill.Params["stat"] != "strength" {
		t.Errorf("tie stat = %v, want strength", skill.Params["stat"])
	}

	// defense strictly weakest -> defense wins over the equal strength/agility.
	got = buildBuildRecordGoals(5, 65, 60, 65, 40, 30)
	skill = nil
	for i := range got {
		if got[i].Type == "skill_target" {
			skill = &got[i]
		}
	}
	if skill.Params["stat"] != "defense" {
		t.Errorf("weakest stat = %v, want defense", skill.Params["stat"])
	}

	// agility strictly weakest -> agility.
	got = buildBuildRecordGoals(5, 65, 65, 60, 40, 30)
	skill = nil
	for i := range got {
		if got[i].Type == "skill_target" {
			skill = &got[i]
		}
	}
	if skill.Params["stat"] != "agility" {
		t.Errorf("weakest stat = %v, want agility", skill.Params["stat"])
	}
}
