package seeding

import (
	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/model"
)

// DefaultWorldSeed is the world seed used when none is supplied. The --seed
// flag that exposes other values is MAT-185; a stable constant is enough to
// make "regenerate with the same seed" hold end-to-end today.
const DefaultWorldSeed int64 = 1

// GeneratePersona derives an AI boxer's persona from (worldSeed, boxerID)
// using the internal/ai seeded-RNG contract. Pure: same inputs -> same
// persona; a different worldSeed -> (with high probability) a different
// persona. No I/O, no wall clock.
func GeneratePersona(worldSeed int64, boxerID int) model.Persona {
	rng := ai.NewRng(personaSeed(worldSeed, boxerID))
	return model.Persona{
		BoxerID:    boxerID,
		Archetype:  pickArchetype(rng.Float64()).Name,
		Aggression: drive(rng),
		Discipline: drive(rng),
		Ambition:   drive(rng),
		Caution:    drive(rng),
		Potential:  drive(rng),
	}
}

// drive returns a seeded trait value in [0, 100] (one decimal). Uniform for
// MAT-180; per-archetype shaping is a MAT-183 refinement.
func drive(rng *ai.Rng) float64 {
	return roundToOneDecimal(rng.Float64() * 100)
}

// personaSeed mixes (worldSeed, boxerID) into a single well-spread int64 seed.
// The SplitMix64 finalizer is a bijection in boxerID for a fixed worldSeed, so
// distinct boxerIDs give distinct seeds (no collisions even past id 1000), and
// the mixing spreads the difference across worlds. The mixing runs in uint64 so
// the 64-bit wrapping arithmetic and logical shifts are well-defined and
// deterministic (the finalizer constants exceed int64 max).
func personaSeed(worldSeed int64, boxerID int) int64 {
	z := uint64(worldSeed) + uint64(boxerID)*0x9E3779B97F4A7C15
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return int64(z ^ (z >> 31))
}

// populationSeed derives the core-generation stream (MAT-185), keyed by batch
// index. Same SplitMix64 base as persona/age/goals, a distinct offset so core
// draws never share randomness with those streams.
func populationSeed(worldSeed int64, index int) int64 {
	return int64(uint64(personaSeed(worldSeed, index)) ^ 0x2545F4914F6CDD1D)
}
