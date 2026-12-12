// Package development is the deterministic AI boxer development engine (MAT-183):
// a pure, versioned function that maps (age, stage, potential, persona traits,
// form, seed) to bounded per-stat deltas. One evaluation runs per boxer per
// period, scheduled through the standard worker event queue.
package development

import (
	"math"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
)

// Version pins this engine's algorithm version so replays can detect engine
// drift (ADR-010 §5.2). It must stay in lockstep with ai.VersionDevelopment.
const Version = ai.VersionDevelopment

// Input is the complete deterministic input for one development evaluation.
type Input struct {
	Age           int
	Stage         domain.CareerStage
	Potential     float64 // 0-100, from persona
	Discipline    float64 // 0-100, from persona
	Ambition      float64 // 0-100, from persona
	WinRate       float64 // 0-1, career record; 0.5 when no fights
	TrainingCount int     // completed sessions this period
	MaxDelta      float64 // bound per stat per evaluation
	Seed          int64
}

// Deltas is the proposed per-stat change for one evaluation, before
// clamping the resulting stat values into [0, 100].
type Deltas struct {
	Strength float64
	Defense  float64
	Agility  float64
}

// ageBase is the raw growth rate for an age band, before persona scaling:
// rising through the early 20s, small in the prime, zero late prime,
// negative through retirement.
func ageBase(age int) float64 {
	switch {
	case age <= 20:
		return 1.0
	case age <= 27:
		return 0.3
	case age <= 30:
		return 0.0
	case age <= 34:
		return -0.5
	default:
		return -1.2
	}
}

// Evaluate returns bounded, deterministic per-stat deltas for one boxer over
// one period. Pure: the same Input (including Seed) always yields the same
// Deltas, so evaluations are replayable in the simulation lab.
func Evaluate(in Input) Deltas {
	if in.MaxDelta <= 0 {
		return Deltas{}
	}

	base := ageBase(in.Age)
	if in.Stage == domain.StageVeteran {
		base *= 1.5
	}
	potentialScale := 0.25 + 0.75*normalize100(in.Potential)
	driveScale := 0.8 + 0.4*normalize100(in.Ambition)
	trainingBoost := 1.0 + math.Min(1.0, 0.25*float64(in.TrainingCount))
	formScale := 0.85 + 0.30*clamp01(in.WinRate)
	target := base * potentialScale * driveScale * trainingBoost * formScale

	// Low discipline loosens the band: jitter spreads up to half of MaxDelta
	// either side of the target, and is fully deterministic from the seed.
	jitterSpread := in.MaxDelta * 0.5 * (1 - normalize100(in.Discipline))
	rng := ai.NewRng(in.Seed)

	jitter := func() float64 {
		return (rng.Float64()*2 - 1) * jitterSpread
	}

	return Deltas{
		Strength: clampDelta(target+jitter(), in.MaxDelta),
		Defense:  clampDelta(target+jitter(), in.MaxDelta),
		Agility:  clampDelta(target+jitter(), in.MaxDelta),
	}
}

// ClampStat adds delta to current and clamps the resulting stat value into
// [0, 100].
func ClampStat(current, delta float64) float64 {
	v := current + delta
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func normalize100(v float64) float64 {
	if v <= 0 {
		return 0
	}
	if v > 100 {
		return 1
	}
	return v / 100
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampDelta(v, max float64) float64 {
	if v < -max {
		return -max
	}
	if v > max {
		return max
	}
	return v
}
