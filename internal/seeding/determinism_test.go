package seeding

import (
	"reflect"
	"sync"
	"testing"

	"github.com/mormm/boxing/internal/ai"
)

// TestGenerateAIPopulation_DeterministicSameSeed pins the core MAT-185
// guarantee: two generations with the same seed and count are row-identical.
func TestGenerateAIPopulation_DeterministicSameSeed(t *testing.T) {
	a := NewPopulationGenerator().GenerateAIPopulation(20, 7, 42)
	b := NewPopulationGenerator().GenerateAIPopulation(20, 7, 42)

	if len(a) != 20 {
		t.Fatalf("Expected 20 boxers, got %d", len(a))
	}
	if !reflect.DeepEqual(a, b) {
		t.Error("Same seed + count produced different populations")
	}
}

// TestGenerateAIPopulation_DiffersBySeed pins that a different seed changes
// the generated world (not just one field).
func TestGenerateAIPopulation_DiffersBySeed(t *testing.T) {
	a := NewPopulationGenerator().GenerateAIPopulation(20, 7, 42)
	c := NewPopulationGenerator().GenerateAIPopulation(20, 7, 43)

	if reflect.DeepEqual(a, c) {
		t.Fatal("Different seeds produced identical populations")
	}

	nameDiffers := false
	for i := range a {
		if a[i].Name.FullName != c[i].Name.FullName {
			nameDiffers = true
			break
		}
	}
	if !nameDiffers {
		t.Error("Different seeds produced identical names across all positions")
	}
}

// TestGenerateAIPopulation_StableAcrossCount pins anti-goal #2 (order-
// independence): boxer i depends only on (seed, i), so a longer batch must not
// reshuffle earlier boxers.
func TestGenerateAIPopulation_StableAcrossCount(t *testing.T) {
	long := NewPopulationGenerator().GenerateAIPopulation(30, 7, 42)
	short := NewPopulationGenerator().GenerateAIPopulation(15, 7, 42)

	for i := 0; i < 15; i++ {
		if !reflect.DeepEqual(long[i], short[i]) {
			t.Errorf("Boxer %d differs between count=30 and count=15 generations", i)
		}
	}
}

// TestGenerateRandomLevel_Pyramid pins the level-pyramid shape: ~50% of
// boxers land in L1–10 over a large sample.
func TestGenerateRandomLevel_Pyramid(t *testing.T) {
	rng := ai.NewRng(99)

	const n = 10000
	low := 0
	for i := 0; i < n; i++ {
		level := GenerateRandomLevel(rng)
		if level < 1 || level > 50 {
			t.Fatalf("Generated invalid level %d", level)
		}
		if level <= 10 {
			low++
		}
	}

	share := float64(low) / float64(n)
	if share < 0.45 || share > 0.55 {
		t.Errorf("L1-10 share %.3f outside expected [0.45, 0.55]", share)
	}
}

// TestRandomArchetype_AllArchetypesAppear pins that all 10 weighted
// archetypes are reachable — a seeded RNG must not silently drop any branch.
func TestRandomArchetype_AllArchetypesAppear(t *testing.T) {
	rng := ai.NewRng(99)

	const n = 10000
	seen := make(map[string]bool)
	for i := 0; i < n; i++ {
		seen[RandomArchetype(rng).Name] = true
	}

	if len(seen) != len(Archetypes) {
		t.Errorf("Expected %d distinct archetypes, got %d (%v)", len(Archetypes), len(seen), seen)
	}
}

// TestGenerateAIBoxer_Concurrent (Review Focus #3) pins that a boxer built
// concurrently equals the one built sequentially — each GenerateAIBoxer is a
// pure function of (userID, worldSeed, index) with no shared RNG state. Run
// under -race (Step 5).
func TestGenerateAIBoxer_Concurrent(t *testing.T) {
	const n = 8
	sequential := make([]AIBoxer, n)
	for k := 0; k < n; k++ {
		sequential[k] = NewPopulationGenerator().GenerateAIBoxer(7, 42, k)
	}

	var wg sync.WaitGroup
	concurrent := make([]AIBoxer, n)
	for k := 0; k < n; k++ {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			concurrent[k] = NewPopulationGenerator().GenerateAIBoxer(7, 42, k)
		}(k)
	}
	wg.Wait()

	for k := 0; k < n; k++ {
		if !reflect.DeepEqual(sequential[k], concurrent[k]) {
			t.Errorf("Boxer %d differs between sequential and concurrent generation", k)
		}
	}
}
