package seeding

import (
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/goals"
	"github.com/mormm/boxing/internal/model"
)

// GenerateInitialGoals derives an AI boxer's seeded initial goal set (MAT-184)
// from (worldSeed, boxerID, persona, boxer, rival pool) using the same pure
// selection engine as live re-selection. Pure: same inputs -> same goals; a
// different worldSeed -> (with high probability) different goals. No I/O, no
// wall clock. At seed time the boxer is unranked with no win streak, so Rank
// and ConsecutiveWins are zero. Select guards out the boxer itself from the
// rival pool, so a pool that accidentally contains boxerID is safe.
func GenerateInitialGoals(worldSeed int64, boxerID int, p model.Persona, b model.Boxer, pool []int) []model.Goal {
	snap := goals.Snapshot{
		BoxerID:   domain.BoxerID(boxerID),
		Archetype: p.Archetype,

		Aggression: p.Aggression,
		Discipline: p.Discipline,
		Ambition:   p.Ambition,
		Caution:    p.Caution,
		Potential:  p.Potential,

		Wins:      b.Wins,
		Losses:    b.Losses,
		Draws:     b.Draws,
		Knockouts: b.Knockouts,
		Rank:      0,

		Strength: b.Strength,
		Defense:  b.Defense,
		Agility:  b.Agility,

		ConsecutiveWins: 0,
		RivalPool:       pool,
		MinActive:       1,
		MaxActive:       3,
		Seed:            goalsSeed(worldSeed, boxerID),
	}
	return goals.Select(snap)
}

// goalsSeed derives a distinct stream from personaSeed (same SplitMix64
// guarantees, a different offset than ageSeed) so goal draws don't share
// randomness with personas or ages.
func goalsSeed(worldSeed int64, boxerID int) int64 {
	// XOR in uint64: the offset exceeds int64 max.
	return int64(uint64(personaSeed(worldSeed, boxerID)) ^ 0x517CC1B727220A95)
}
