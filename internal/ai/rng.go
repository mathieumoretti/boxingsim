package ai

import (
	"math/rand"
	"time"

	"github.com/mormm/boxing/internal/domain"
)

// Rng is a seeded random source for AI decisions. It is NOT concurrency-safe:
// create a fresh Rng per decision and use it sequentially (one *ai.Rng per
// decision, never shared across goroutines — see docs/ai-decision-logging-contract.md).
type Rng struct {
	r *rand.Rand
}

// NewRng returns a deterministic RNG seeded with seed, mirroring the
// internal/fight engine pattern (rand.New(rand.NewSource(seed))).
func NewRng(seed int64) *Rng {
	return &Rng{r: rand.New(rand.NewSource(seed))}
}

// SeedForBoxer computes the house seed formula (ADR-010 §5.3):
// seed = boxerID*1000 + gameHour.
func SeedForBoxer(boxerID, gameHour int64) int64 {
	return boxerID*1000 + gameHour
}

// SeedAt derives the seed for a boxer at a given game time, bucketing the
// absolute (UTC) hour so the same game time yields the same seed on any
// machine or timezone.
func SeedAt(boxerID domain.BoxerID, gameTime domain.GameTime) int64 {
	return SeedForBoxer(int64(boxerID), gameTime.AsTime().Unix()/3600)
}

// Float64 returns the next pseudo-random float64 in [0,1).
func (g *Rng) Float64() float64 {
	return g.r.Float64()
}

// Intn returns the next pseudo-random int in [0,n).
func (g *Rng) Intn(n int) int {
	return g.r.Intn(n)
}

// Shuffle pseudo-randomly permutes n items using swap.
func (g *Rng) Shuffle(n int, swap func(i, j int)) {
	g.r.Shuffle(n, swap)
}

// Pick returns a uniform pseudo-random int in [0,n), or 0 when n <= 0.
func (g *Rng) Pick(n int) int {
	if n <= 0 {
		return 0
	}
	return g.r.Intn(n)
}

// Jitter returns base offset by a uniform amount in [-pct%, +pct%).
// It returns base unchanged when base <= 0 or pct <= 0.
func (g *Rng) Jitter(base time.Duration, pct int) time.Duration {
	if base <= 0 || pct <= 0 {
		return base
	}
	offset := g.Float64()*2 - 1 // in [-1, 1)
	delta := int64(float64(base) * (float64(pct) / 100) * offset)
	return time.Duration(int64(base) + delta)
}
