package condition_test

import (
	"testing"

	"github.com/mormm/boxing/internal/condition"
)

func baseInput() condition.Input {
	return condition.Input{
		Discipline: 50, Caution: 50, Ambition: 50, Aggression: 50,
		Health: 90, Energy: 80, Fatigue: 20,
		UpcomingFightHours: -1, GoalsRewardTraining: false,
		TrainingTypes: []int{3},
		MaxTrainHours: 8, MinRestHours: 4, MaxRestHours: 24,
		TrainEnergyFloor: 30, FightLeadHours: 24, Seed: 12345,
	}
}

func TestReplayDeterminism(t *testing.T) {
	in := baseInput()
	a, b := condition.Evaluate(in), condition.Evaluate(in)
	if a != b {
		t.Fatalf("Evaluate not deterministic: %+v vs %+v", a, b)
	}
}

func TestForcedStateIsAlwaysIdle(t *testing.T) {
	for _, on := range []bool{true, false} {
		in := baseInput()
		in.OnForcedRest, in.OnForcedRecovery = on, !on
		if p := condition.Evaluate(in); p.Action != condition.ActionIdle {
			t.Fatalf("forced state must be idle, got %v", p.Action)
		}
	}
}

func TestNearFightNeverTrains(t *testing.T) {
	in := baseInput()         // fresh, has a training type
	in.UpcomingFightHours = 5 // inside the 24h lead window
	for seed := int64(0); seed < 50; seed++ {
		in.Seed = seed
		if p := condition.Evaluate(in); p.Action == condition.ActionTrain {
			t.Fatalf("seed %d: must not train within fight lead window", seed)
		}
	}
}

func TestFatiguedRestsWithinBounds(t *testing.T) {
	in := baseInput()
	in.Fatigue = 90 // >= 80 threshold
	in.UpcomingFightHours = -1
	p := condition.Evaluate(in)
	if p.Action != condition.ActionRest {
		t.Fatalf("want rest, got %v", p.Action)
	}
	if p.RestHours < in.MinRestHours || p.RestHours > in.MaxRestHours {
		t.Fatalf("rest hours %d out of bounds [%d,%d]", p.RestHours, in.MinRestHours, in.MaxRestHours)
	}
}

func TestLowEnergyRests(t *testing.T) {
	in := baseInput()
	in.Energy = 10 // below the 30 floor
	in.UpcomingFightHours = -1
	if p := condition.Evaluate(in); p.Action != condition.ActionRest {
		t.Fatalf("want rest on low energy, got %v", p.Action)
	}
}

func TestFreshTrainsWithinBounds(t *testing.T) {
	in := baseInput() // fresh, types=[3], no fight
	p := condition.Evaluate(in)
	if p.Action != condition.ActionTrain {
		t.Fatalf("want train, got %v", p.Action)
	}
	if p.TrainHours <= 0 || p.TrainHours > in.MaxTrainHours {
		t.Fatalf("train hours %f out of bounds (0,%f]", p.TrainHours, in.MaxTrainHours)
	}
	found := false
	for _, id := range in.TrainingTypes {
		if id == p.TrainingTypeID {
			found = true
		}
	}
	if !found {
		t.Fatalf("training type %d not in candidate set %v", p.TrainingTypeID, in.TrainingTypes)
	}
}

func TestNoTypesIsIdle(t *testing.T) {
	in := baseInput()
	in.TrainingTypes = nil
	if p := condition.Evaluate(in); p.Action != condition.ActionIdle {
		t.Fatalf("want idle with no training types, got %v", p.Action)
	}
}

func TestDisciplineMonotonicTrain(t *testing.T) {
	lo, hi := baseInput(), baseInput()
	lo.Discipline, hi.Discipline = 10, 95
	loL, hiL := condition.Evaluate(lo), condition.Evaluate(hi)
	if loL.Action == condition.ActionTrain && hiL.Action == condition.ActionTrain &&
		hiL.TrainHours < loL.TrainHours {
		t.Fatalf("higher discipline should train at least as long: %f < %f", hiL.TrainHours, loL.TrainHours)
	}
}

func TestCautionMonotonicRest(t *testing.T) {
	lo, hi := baseInput(), baseInput()
	lo.Fatigue, hi.Fatigue = 90, 90
	lo.Caution, hi.Caution = 10, 95
	loR, hiR := condition.Evaluate(lo), condition.Evaluate(hi)
	if loR.Action == condition.ActionRest && hiR.Action == condition.ActionRest &&
		hiR.RestHours < loR.RestHours {
		t.Fatalf("higher caution should rest at least as long: %d < %d", hiR.RestHours, loR.RestHours)
	}
}

func TestRNGNeverFlipsForcedGate(t *testing.T) {
	in := baseInput()
	in.OnForcedRest = true
	for seed := int64(0); seed < 100; seed++ {
		in.Seed = seed
		if p := condition.Evaluate(in); p.Action != condition.ActionIdle {
			t.Fatalf("seed %d: forced gate must be seed-independent, got %v", seed, p.Action)
		}
	}
}
