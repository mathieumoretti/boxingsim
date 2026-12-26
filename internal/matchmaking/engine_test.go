package matchmaking

import (
	"math"
	"reflect"
	"testing"
)

func baseInput() Input {
	return Input{MyRank: 30, MyLevel: 10, Aggression: 50, Caution: 50, Seed: 42}
}

func TestEvaluate_SelectsHighestUtility(t *testing.T) {
	in := baseInput()
	in.Candidates = []Candidate{
		{ID: 1, Rank: 28, Level: 10, Fit: 0.9},
		{ID: 2, Rank: 32, Level: 10, Fit: 0.5},
		{ID: 3, Rank: 31, Level: 11, Fit: 0.7},
	}
	res := Evaluate(in)
	if res.Chosen != 1 {
		t.Fatalf("Chosen = %d, want 1 (utilities: %v)", res.Chosen, res.Utilities)
	}
	if res.Reason != ReasonSelected {
		t.Fatalf("Reason = %q, want %q", res.Reason, ReasonSelected)
	}
}

func TestEvaluate_TieSeededDeterministic(t *testing.T) {
	in := baseInput()
	in.Candidates = []Candidate{
		{ID: 1, Rank: 30, Level: 10, Fit: 0.8},
		{ID: 2, Rank: 30, Level: 10, Fit: 0.8},
	}
	first := Evaluate(in)
	for i := 0; i < 3; i++ {
		got := Evaluate(in)
		if !reflect.DeepEqual(got, first) {
			t.Fatalf("replay %d: %+v, want identical to %+v", i, got, first)
		}
	}
	if first.Chosen != 1 && first.Chosen != 2 {
		t.Fatalf("Chosen = %d, want 1 or 2", first.Chosen)
	}
}

func TestEvaluate_RivalTargetPreferred(t *testing.T) {
	in := baseInput()
	in.Candidates = []Candidate{
		{ID: 1, Rank: 28, Level: 10, Fit: 0.7},
		{ID: 2, Rank: 32, Level: 10, Fit: 0.5, IsRivalTarget: true},
	}
	res := Evaluate(in)
	if res.Chosen != 2 {
		t.Fatalf("Chosen = %d, want 2 (rival target; utilities: %v)", res.Chosen, res.Utilities)
	}
}

func TestEvaluate_RankTargetBias(t *testing.T) {
	in := baseInput()
	in.RankTarget = 10
	in.Candidates = []Candidate{
		{ID: 1, Rank: 9, Level: 10, Fit: 0.5},
		{ID: 2, Rank: 20, Level: 10, Fit: 0.6},
	}
	res := Evaluate(in)
	if res.Chosen != 1 {
		t.Fatalf("Chosen = %d, want 1 (rank target bias; utilities: %v)", res.Chosen, res.Utilities)
	}
}

func TestEvaluate_PersonaLean(t *testing.T) {
	cands := func() []Candidate {
		return []Candidate{
			{ID: 1, Rank: 5, Level: 10, Fit: 0.8},
			{ID: 2, Rank: 50, Level: 10, Fit: 0.8},
		}
	}

	in := baseInput()
	in.MyRank = 20
	in.Aggression = 90
	in.Caution = 10
	in.Candidates = cands()
	if res := Evaluate(in); res.Chosen != 1 {
		t.Fatalf("aggressive: Chosen = %d, want 1 (tougher opponent; utilities: %v)", res.Chosen, res.Utilities)
	}

	in = baseInput()
	in.MyRank = 20
	in.Aggression = 10
	in.Caution = 90
	in.Candidates = cands()
	if res := Evaluate(in); res.Chosen != 2 {
		t.Fatalf("cautious: Chosen = %d, want 2 (softer opponent; utilities: %v)", res.Chosen, res.Utilities)
	}
}

func TestEvaluate_AllIneligible(t *testing.T) {
	in := baseInput()
	in.Candidates = []Candidate{
		{ID: 1, Rank: 30, Level: 25, Fit: 0.9},
		{ID: 2, Rank: 30, Level: 25, Fit: 0.9},
	}
	res := Evaluate(in)
	if res.Chosen != 0 || res.Reason != ReasonNoEligible {
		t.Fatalf("got Chosen=%d Reason=%q, want 0/%q", res.Chosen, res.Reason, ReasonNoEligible)
	}

	empty := baseInput()
	res = Evaluate(empty)
	if res.Chosen != 0 || res.Reason != ReasonNoCandidates {
		t.Fatalf("got Chosen=%d Reason=%q, want 0/%q", res.Chosen, res.Reason, ReasonNoCandidates)
	}
}

func TestEvaluate_UnrankedInputs(t *testing.T) {
	in := baseInput()
	in.MyRank = 0
	in.RankTarget = 10
	in.Candidates = []Candidate{
		{ID: 1, Rank: 0, Level: 10, Fit: 0.6},
		{ID: 2, Rank: 5, Level: 10, Fit: 0.4},
	}
	res := Evaluate(in)
	if res.Chosen != 1 {
		t.Fatalf("Chosen = %d, want 1 (utilities: %v)", res.Chosen, res.Utilities)
	}
	for id, u := range res.Utilities {
		if math.IsNaN(u) || math.IsInf(u, 0) {
			t.Fatalf("utility for candidate %s is %v, want a finite value", id, u)
		}
	}
}

func TestEvaluate_ReplayIdentical(t *testing.T) {
	in := baseInput()
	in.MyRank = 20
	in.RankTarget = 10
	in.Aggression = 80
	in.Caution = 30
	in.Candidates = []Candidate{
		{ID: 1, Rank: 9, Level: 10, Fit: 0.5},
		{ID: 2, Rank: 20, Level: 10, Fit: 0.6},
		{ID: 3, Rank: 12, Level: 9, Fit: 0.55, IsRivalTarget: true},
	}
	first := Evaluate(in)
	second := Evaluate(in)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("replay mismatch: %+v vs %+v", first, second)
	}
}
