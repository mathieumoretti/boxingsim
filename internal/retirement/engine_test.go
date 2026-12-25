package retirement

import (
	"testing"

	"github.com/mormm/boxing/internal/domain"
)

// youngHealthy is a boxer that should NOT retire under any rule: young,
// non-veteran, healthy, and unbeaten-recent. Used as the base for single-rule
// tests so only the field under test changes.
func youngHealthy() Input {
	return Input{
		Age:          20,
		Stage:        domain.StageContender,
		Discipline:   70,
		Ambition:     50,
		Health:       100,
		FatigueScore: 10,
	}
}

func TestEvaluate_GoalOverridesEverything(t *testing.T) {
	// Young healthy boxer with an achieved retirement goal retires on goal.
	in := youngHealthy()
	in.HasRetirementGoal = true
	out := Evaluate(in)
	if !out.Retire || out.Rule != RuleGoal {
		t.Fatalf("goal: Evaluate = %+v, want Retire Rule=goal", out)
	}

	// Goal outranks age, burnout, and losing streak all at once.
	in = Input{
		Age:               45, // veteran age
		Stage:             domain.StageVeteran,
		Discipline:        10,
		Ambition:          10,
		Health:            10, // burnout
		FatigueScore:      95,
		ConsecutiveLosses: 9,
		HasRetirementGoal: true,
	}
	out = Evaluate(in)
	if !out.Retire || out.Rule != RuleGoal {
		t.Fatalf("goal priority: Evaluate = %+v, want Rule=goal", out)
	}
}

func TestEvaluate_Age_VeteranRetires(t *testing.T) {
	// Veteran (age 38) with no ambition: threshold 38, age 38 >= 38.
	in := Input{
		Age:        38,
		Stage:      domain.StageVeteran,
		Discipline: 70,
		Ambition:   0,
		Health:     100,
	}
	out := Evaluate(in)
	if !out.Retire || out.Rule != RuleAge {
		t.Fatalf("veteran age: Evaluate = %+v, want Retire Rule=age", out)
	}
}

func TestEvaluate_Age_AmbitionExtendsCeiling(t *testing.T) {
	// Veteran age 38 with max ambition: bonus 4 -> threshold 42, 38 < 42.
	in := Input{
		Age:        38,
		Stage:      domain.StageVeteran,
		Discipline: 70,
		Ambition:   100,
		Health:     100,
	}
	if out := Evaluate(in); out.Retire {
		t.Fatalf("ambitious veteran at 38: Evaluate = %+v, want not retired", out)
	}

	// Same boxer at 42: 42 >= 42.
	in.Age = 42
	out := Evaluate(in)
	if !out.Retire || out.Rule != RuleAge {
		t.Fatalf("ambitious veteran at 42: Evaluate = %+v, want Retire Rule=age", out)
	}
}

func TestEvaluate_Age_YoungBoxerNotRetired(t *testing.T) {
	out := Evaluate(youngHealthy())
	if out.Retire {
		t.Fatalf("young healthy: Evaluate = %+v, want not retired", out)
	}
}

func TestEvaluate_Burnout_Thresholds(t *testing.T) {
	// All three burnout conditions met.
	in := youngHealthy()
	in.Health = 20
	in.FatigueScore = 85
	in.Discipline = 30
	if out := Evaluate(in); !out.Retire || out.Rule != RuleBurnout {
		t.Fatalf("burnout: Evaluate = %+v, want Retire Rule=burnout", out)
	}

	// Each near-miss must NOT retire.
	cases := map[string]Input{
		"health too high":     {Age: 20, Stage: domain.StageContender, Discipline: 30, Health: 30, FatigueScore: 85},
		"fatigue too low":     {Age: 20, Stage: domain.StageContender, Discipline: 30, Health: 20, FatigueScore: 75},
		"discipline too high": {Age: 20, Stage: domain.StageContender, Discipline: 45, Health: 20, FatigueScore: 85},
	}
	for name, c := range cases {
		if out := Evaluate(c); out.Retire {
			t.Fatalf("burnout near-miss (%s): Evaluate = %+v, want not retired", name, out)
		}
	}
}

func TestEvaluate_LosingStreak_Boundary(t *testing.T) {
	// Base min streak 4 (ambition 0): 4 losses retires, 3 do not.
	win := Input{Age: 20, Stage: domain.StageContender, Discipline: 70, Ambition: 0, Health: 100, ConsecutiveLosses: 4}
	if out := Evaluate(win); !out.Retire || out.Rule != RuleLosingStreak {
		t.Fatalf("4 losses: Evaluate = %+v, want Retire Rule=losing_streak", out)
	}
	win.ConsecutiveLosses = 3
	if out := Evaluate(win); out.Retire {
		t.Fatalf("3 losses: Evaluate = %+v, want not retired", out)
	}

	// Max ambition: min streak 8. 5 losses no, 8 losses yes.
	amb := Input{Age: 20, Stage: domain.StageContender, Discipline: 70, Ambition: 100, Health: 100, ConsecutiveLosses: 5}
	if out := Evaluate(amb); out.Retire {
		t.Fatalf("ambitious 5 losses: Evaluate = %+v, want not retired", out)
	}
	amb.ConsecutiveLosses = 8
	if out := Evaluate(amb); !out.Retire || out.Rule != RuleLosingStreak {
		t.Fatalf("ambitious 8 losses: Evaluate = %+v, want Retire Rule=losing_streak", out)
	}
}

func TestEvaluate_Priority(t *testing.T) {
	// Age + burnout + losing streak (no goal) -> age wins.
	in := Input{
		Age:               40,
		Stage:             domain.StageVeteran,
		Discipline:        10,
		Ambition:          10,
		Health:            10,
		FatigueScore:      95,
		ConsecutiveLosses: 9,
	}
	if out := Evaluate(in); out.Rule != RuleAge {
		t.Fatalf("age priority: Evaluate = %+v, want Rule=age", out)
	}

	// Burnout + losing streak (young, no goal, not age) -> burnout wins.
	in = Input{
		Age:               20,
		Stage:             domain.StageContender,
		Discipline:        10,
		Ambition:          10,
		Health:            10,
		FatigueScore:      95,
		ConsecutiveLosses: 9,
	}
	if out := Evaluate(in); out.Rule != RuleBurnout {
		t.Fatalf("burnout priority: Evaluate = %+v, want Rule=burnout", out)
	}
}

func TestEvaluate_ReplayDeterminism(t *testing.T) {
	retire := Input{
		Age: 38, Stage: domain.StageVeteran, Discipline: 70, Ambition: 0,
		Health: 100, FatigueScore: 10, ConsecutiveLosses: 2,
	}
	nonRetire := youngHealthy()

	first := Evaluate(retire)
	for i := 0; i < 5; i++ {
		if again := Evaluate(retire); again != first {
			t.Fatalf("replay retire: Evaluate drifted to %+v from %+v", again, first)
		}
	}
	second := Evaluate(nonRetire)
	for i := 0; i < 5; i++ {
		if again := Evaluate(nonRetire); again != second {
			t.Fatalf("replay non-retire: Evaluate drifted to %+v from %+v", again, second)
		}
	}
}
