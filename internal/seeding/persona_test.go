package seeding

import (
	"testing"

	"github.com/mormm/boxing/internal/ai"
)

func TestGeneratePersona_Deterministic(t *testing.T) {
	want := GeneratePersona(1, 42)
	for i := 0; i < 5; i++ {
		if got := GeneratePersona(1, 42); got != want {
			t.Fatalf("GeneratePersona(1,42) not stable across calls: %+v vs %+v", got, want)
		}
	}
}

func TestGeneratePersona_SeedMatters(t *testing.T) {
	if GeneratePersona(0, 42) == GeneratePersona(1, 42) {
		t.Fatal("persona should differ when worldSeed differs (0 vs 1)")
	}
	if GeneratePersona(1, 42) == GeneratePersona(2, 42) {
		t.Fatal("persona should differ for distinct world seeds (1 vs 2)")
	}
}

func TestGeneratePersona_BoxerIDMatters(t *testing.T) {
	if GeneratePersona(1, 1) == GeneratePersona(1, 2) {
		t.Fatal("persona should differ when boxerID differs")
	}
	if GeneratePersona(1, 1000) == GeneratePersona(1, 1001) {
		t.Fatal("persona must not collide across adjacent boxer ids")
	}
}

func TestGeneratePersona_RangesAndArchetype(t *testing.T) {
	for seed := int64(0); seed <= 3; seed++ {
		p := GeneratePersona(seed, 7)
		traits := map[string]float64{
			"aggression": p.Aggression, "discipline": p.Discipline,
			"ambition": p.Ambition, "caution": p.Caution, "potential": p.Potential,
		}
		for name, v := range traits {
			if v < 0 || v > 100 { // inclusive: drive() can round up to exactly 100.0
				t.Fatalf("%s = %v out of [0,100]", name, v)
			}
		}
		if !ValidArchetype(p.Archetype) {
			t.Fatalf("archetype %q not in the closed vocabulary", p.Archetype)
		}
		if p.BoxerID != 7 {
			t.Fatalf("BoxerID = %d, want 7", p.BoxerID)
		}
	}
}

func TestPersonaSeed_NoCollisionsForDistinctIDs(t *testing.T) {
	seen := make(map[int64]int)
	for id := 1; id <= 2000; id++ {
		s := personaSeed(1, id)
		if first, dup := seen[s]; dup {
			t.Fatalf("personaSeed collision: boxerID %d and %d both map to %d", first, id, s)
		}
		seen[s] = id
	}
}

func TestPickArchetype_WeightTable(t *testing.T) {
	// Pins the weight table (cumulative 0.15,0.30,0.40,0.45,0.65,0.75,0.83,0.93,0.98,1.00).
	cases := []struct {
		r    float64
		want string
	}{
		{0.00, "Brawler"},
		{0.14, "Brawler"},
		{0.16, "Technician"},
		{0.29, "Technician"},
		{0.50, "All-Rounder"},
		{0.99, "Pressure Fighter"},
	}
	for _, c := range cases {
		if got := pickArchetype(c.r).Name; got != c.want {
			t.Fatalf("pickArchetype(%v) = %q, want %q", c.r, got, c.want)
		}
	}
	// Deterministic path: the same seeded first draw yields the same archetype.
	r1 := ai.NewRng(99).Float64()
	r2 := ai.NewRng(99).Float64()
	if pickArchetype(r1) != pickArchetype(r2) {
		t.Fatal("pickArchetype must be a pure function of its draw")
	}
}

func TestValidArchetype(t *testing.T) {
	for _, a := range Archetypes {
		if !ValidArchetype(a.Name) {
			t.Fatalf("ValidArchetype(%q) = false, want true", a.Name)
		}
	}
	if ValidArchetype("Not A Real Archetype") {
		t.Fatal("ValidArchetype(bogus) = true, want false")
	}
}
