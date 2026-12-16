package seeding

import (
	"reflect"
	"testing"

	"github.com/mormm/boxing/internal/model"
)

func samplePersona(boxerID int) model.Persona {
	return model.Persona{
		BoxerID:    boxerID,
		Archetype:  "power",
		Aggression: 70,
		Discipline: 55,
		Ambition:   62,
		Caution:    38,
		Potential:  45,
	}
}

func sampleBoxer() model.Boxer {
	return model.Boxer{
		Wins:      12,
		Losses:    5,
		Draws:     1,
		Knockouts: 3,
		Strength:  70,
		Defense:   60,
		Agility:   65,
	}
}

func TestGenerateInitialGoals_Deterministic(t *testing.T) {
	a := GenerateInitialGoals(1, 42, samplePersona(42), sampleBoxer(), []int{1, 2, 3})
	b := GenerateInitialGoals(1, 42, samplePersona(42), sampleBoxer(), []int{1, 2, 3})
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("same inputs produced different goal sets:\n%v\n%v", a, b)
	}
	// A different worldSeed changes the draw stream: across the population at
	// least one boxer's goal set must differ (per-boxer collision ~1/9, all
	// 20 colliding is ~2.5e-20 — deterministic for all practical purposes).
	different := 0
	for i := 0; i < 20; i++ {
		boxerID := 400 + i
		if !reflect.DeepEqual(
			GenerateInitialGoals(1, boxerID, samplePersona(boxerID), sampleBoxer(), []int{1, 2, 3}),
			GenerateInitialGoals(2, boxerID, samplePersona(boxerID), sampleBoxer(), []int{1, 2, 3})) {
			different++
		}
	}
	if different == 0 {
		t.Fatalf("worldSeed 1 vs 2 produced identical goal sets for all 20 boxers")
	}
}

func TestGenerateInitialGoals_CountBounds(t *testing.T) {
	for i := 0; i < 20; i++ {
		boxerID := 100 + i
		gs := GenerateInitialGoals(int64(i), boxerID, samplePersona(boxerID), sampleBoxer(), []int{1, 2, 3, 4, 5})
		if len(gs) < 1 || len(gs) > 3 {
			t.Fatalf("seed=%d boxer=%d: got %d goals, want 1..3", int64(i), boxerID, len(gs))
		}
	}
}

func TestGenerateInitialGoals_NoSelfRival(t *testing.T) {
	for i := 0; i < 20; i++ {
		boxerID := 200 + i
		pool := []int{1, boxerID, 3} // pool deliberately contains the boxer itself
		gs := GenerateInitialGoals(int64(i), boxerID, samplePersona(boxerID), sampleBoxer(), pool)
		for _, g := range gs {
			if g.Type != "rival_challenge" {
				continue
			}
			if id, _ := g.Params["boxer_id"].(int); id == boxerID {
				t.Fatalf("rival_challenge targets the boxer itself (boxerID=%d)", boxerID)
			}
		}
	}
}

func TestGenerateInitialGoals_EmptyPoolSkipsRival(t *testing.T) {
	gs := GenerateInitialGoals(1, 300, samplePersona(300), sampleBoxer(), nil)
	for _, g := range gs {
		if g.Type == "rival_challenge" {
			t.Fatalf("rival_challenge emitted with an empty rival pool")
		}
	}
}
