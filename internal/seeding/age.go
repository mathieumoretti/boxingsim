package seeding

import "github.com/mormm/boxing/internal/ai"

// GenerateAge derives an AI boxer's seeded age from (worldSeed, boxerID,
// level, totalFights) per MAT-182. Pure: same inputs -> same age; a
// different worldSeed -> (with high probability) a different age. No I/O, no
// wall clock. Higher level and more career fights make the boxer older; the
// result is always within [17, 40].
func GenerateAge(worldSeed int64, boxerID, level, totalFights int) int {
	base := 18
	base += min(level/5, 8)
	base += min(totalFights/10, 6)
	age := base + ai.NewRng(ageSeed(worldSeed, boxerID)).Intn(7) - 3
	if age < 17 {
		return 17
	}
	if age > 40 {
		return 40
	}
	return age
}

// ageSeed derives a distinct stream from personaSeed (same SplitMix64
// guarantees, different offset) so ages and persona traits don't share draws.
func ageSeed(worldSeed int64, boxerID int) int64 {
	// XOR in uint64: the offset exceeds int64 max.
	return int64(uint64(personaSeed(worldSeed, boxerID)) ^ 0x9E3779B97F4A7C15)
}
