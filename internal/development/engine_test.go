package development

import (
	"testing"

	"github.com/mormm/boxing/internal/domain"
)

func baseInput() Input {
	return Input{
		Age:           19,
		Stage:         domain.StageRookie,
		Potential:     90,
		Discipline:    80,
		Ambition:      80,
		WinRate:       0.5,
		TrainingCount: 0,
		MaxDelta:      3.0,
		Seed:          42,
	}
}

func TestEvaluate_YoungHighPotential_Grows(t *testing.T) {
	d := Evaluate(baseInput())
	if d.Strength <= 0 || d.Defense <= 0 || d.Agility <= 0 {
		t.Fatalf("young high-potential boxer should grow all stats, got %+v", d)
	}
}

func TestEvaluate_Veteran_Declines(t *testing.T) {
	in := baseInput()
	in.Age = 36
	in.Stage = domain.StageVeteran
	in.Potential = 30
	in.Discipline = 50
	in.Ambition = 50
	in.WinRate = 0.3

	d := Evaluate(in)
	if d.Strength >= 0 || d.Defense >= 0 || d.Agility >= 0 {
		t.Fatalf("aging veteran should decline all stats, got %+v", d)
	}
}

func TestEvaluate_Prime_MovesLessThanYoung(t *testing.T) {
	young := Evaluate(baseInput())

	in := baseInput()
	in.Age = 26
	in.Stage = domain.StageContender
	in.Potential = 50
	prime := Evaluate(in)

	for name, pair := range map[string][2]float64{
		"strength": {young.Strength, prime.Strength},
		"defense":  {young.Defense, prime.Defense},
		"agility":  {young.Agility, prime.Agility},
	} {
		youngDelta, primeDelta := pair[0], pair[1]
		if abs(primeDelta) >= abs(youngDelta) {
			t.Errorf("%s: prime |%v| should be < young |%v|", name, primeDelta, youngDelta)
		}
	}
}

func TestEvaluate_MidCareerZeroBase_BoundedByJitter(t *testing.T) {
	in := baseInput()
	in.Age = 29 // zero base growth band
	in.Stage = domain.StageContender
	in.Discipline = 0 // max jitter

	maxDelta := in.MaxDelta
	jitterSpread := maxDelta * 0.5 // discipline 0 => full spread
	d := Evaluate(in)
	if abs(d.Strength) > jitterSpread || abs(d.Defense) > jitterSpread || abs(d.Agility) > jitterSpread {
		t.Fatalf("zero-base deltas must stay within jitter spread %v, got %+v", jitterSpread, d)
	}
}

func TestEvaluate_BoundsGrid(t *testing.T) {
	ages := []int{17, 19, 22, 26, 29, 32, 36, 42}
	potentials := []float64{0, 25, 50, 75, 100}
	seeds := []int64{1, 7, 99}

	for _, age := range ages {
		for _, pot := range potentials {
			for _, seed := range seeds {
				in := baseInput()
				in.Age = age
				in.Potential = pot
				in.Seed = seed
				d := Evaluate(in)
				if abs(d.Strength) > in.MaxDelta || abs(d.Defense) > in.MaxDelta || abs(d.Agility) > in.MaxDelta {
					t.Fatalf("delta exceeds bound: age=%d pot=%.0f seed=%d got %+v", age, pot, seed, d)
				}
			}
		}
	}
}

func TestEvaluate_ReplayDeterminism(t *testing.T) {
	in := baseInput()
	first := Evaluate(in)
	for i := 0; i < 5; i++ {
		again := Evaluate(in)
		if again != first {
			t.Fatalf("replay mismatch: %+v vs %+v", again, first)
		}
	}
}

func TestEvaluate_ZeroMaxDelta_NoChange(t *testing.T) {
	in := baseInput()
	in.MaxDelta = 0
	d := Evaluate(in)
	if d != (Deltas{}) {
		t.Fatalf("MaxDelta 0 must yield zero deltas, got %+v", d)
	}
}

func TestClampStat(t *testing.T) {
	cases := []struct {
		name     string
		current  float64
		delta    float64
		expected float64
	}{
		{"mid-range", 50, 3, 53},
		{"mid-range negative", 50, -3, 47},
		{"clamp at 100", 99, 5, 100},
		{"clamp at 0", 1, -5, 0},
		{"no movement", 42, 0, 42},
	}
	for _, tc := range cases {
		if got := ClampStat(tc.current, tc.delta); got != tc.expected {
			t.Errorf("%s: ClampStat(%v, %v) = %v, want %v", tc.name, tc.current, tc.delta, got, tc.expected)
		}
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
