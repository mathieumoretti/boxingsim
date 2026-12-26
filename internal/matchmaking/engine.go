// Package matchmaking is the pure, deterministic AI-versus-AI opponent
// selection engine for MAT-189. It composes a utility per candidate from
// base fit, goal relevance, and persona lean, then delegates the selection
// (highest utility, seeded tie-break) to the shared ai.Decide reference.
//
// The engine is pure: no I/O, no wall clock, no DB access. Given the same
// Input it always returns the same Result (MAT-179 / ADR-010 determinism).
package matchmaking

import (
	"math"
	"sort"
	"strconv"

	"github.com/mormm/boxing/internal/ai"
)

// Version is the algorithm version of this engine (semver, ADR-010 §5.2).
const Version = ai.VersionMatchmaking

// Utility weights (design doc §Design): base fit dominates, goal relevance
// next, persona lean the nudge.
const (
	WeightFit     = 0.5
	WeightGoal    = 0.3
	WeightPersona = 0.2

	// MaxLevelDifference is the hard mismatch filter ("no blowup
	// mismatches"). It mirrors service.MaxLevelDifference; kept here so the
	// engine stays dependency-free (same approach as
	// condition.ExhaustionThreshold).
	MaxLevelDifference = 10
)

// Result.Reason values.
const (
	ReasonSelected     = "selected"
	ReasonNoCandidates = "no_candidates"
	ReasonNoEligible   = "no_eligible"
)

// Candidate is one scored opponent. Rank 0 means unranked; Fit is the base
// similarity (0-1) precomputed by the caller from shared scoring.
type Candidate struct {
	ID            int
	Rank          int
	Level         int
	Fit           float64
	IsRivalTarget bool
}

// Input is the full selection snapshot. MyRank 0 = unranked; RankTarget 0 =
// no active rank_target goal. Seed drives the deterministic tie-break.
type Input struct {
	MyRank     int
	MyLevel    int
	Aggression float64 // 0-100
	Caution    float64 // 0-100
	RankTarget int
	Candidates []Candidate
	Seed       int64
}

// Result is the engine's outcome. Chosen 0 = no selection; Utilities is
// keyed by candidate id (string) and present for every eligible candidate.
type Result struct {
	Chosen    int
	Reason    string
	Utilities map[string]float64
	Weights   map[string]float64
}

func weights() map[string]float64 {
	return map[string]float64{
		"fit":     WeightFit,
		"goal":    WeightGoal,
		"persona": WeightPersona,
	}
}

// Evaluate selects the best candidate for the boxer described by in. Pure
// and deterministic: same Input, same Result.
func Evaluate(in Input) Result {
	if len(in.Candidates) == 0 {
		return Result{Chosen: 0, Reason: ReasonNoCandidates, Utilities: map[string]float64{}, Weights: weights()}
	}

	eligible := make([]Candidate, 0, len(in.Candidates))
	for _, c := range in.Candidates {
		if absInt(c.Level-in.MyLevel) <= MaxLevelDifference {
			eligible = append(eligible, c)
		}
	}
	if len(eligible) == 0 {
		return Result{Chosen: 0, Reason: ReasonNoEligible, Utilities: map[string]float64{}, Weights: weights()}
	}

	// Stable key before scoring: unranked last, then rank asc, then id asc
	// (ADR-010: deterministic ordering; the seeded RNG is the only variation).
	sort.SliceStable(eligible, func(i, j int) bool {
		ri, rj := eligible[i].Rank, eligible[j].Rank
		if (ri == 0) != (rj == 0) {
			return rj == 0
		}
		if ri != rj {
			return ri < rj
		}
		return eligible[i].ID < eligible[j].ID
	})

	cands := make([]ai.Candidate, 0, len(eligible))
	for _, c := range eligible {
		u := round6(WeightFit*c.Fit + WeightGoal*goalFit(c, in) + WeightPersona*personaFit(c, in))
		id := strconv.Itoa(c.ID)
		cands = append(cands, ai.Candidate{Action: id, Utility: u})
	}

	d, err := ai.Decide(ai.Snapshot{Candidates: cands}, ai.NewRng(in.Seed))
	if err != nil {
		// Unreachable with a non-empty candidate set; fail safe as a skip.
		return Result{Chosen: 0, Reason: ReasonNoEligible, Utilities: map[string]float64{}, Weights: weights()}
	}
	chosen, err := strconv.Atoi(d.Chosen)
	if err != nil {
		return Result{Chosen: 0, Reason: ReasonNoEligible, Utilities: d.Utilities, Weights: weights()}
	}
	return Result{Chosen: chosen, Reason: ReasonSelected, Utilities: d.Utilities, Weights: weights()}
}

// goalFit is the goal-relevance utility (0-1): a rival_challenge target is
// the strongest fight motivation; a rank_target biases toward the target
// rank (climb bias); otherwise neutral.
func goalFit(c Candidate, in Input) float64 {
	if c.IsRivalTarget {
		return 1.0
	}
	if in.RankTarget <= 0 {
		return 0.5
	}
	if c.Rank == 0 { // unranked candidate: neutral
		return 0.5
	}
	prox := 1.0 - float64(absInt(c.Rank-in.RankTarget))/float64(in.RankTarget)
	if prox < 0 {
		prox = 0
	}
	return 0.5 + 0.5*prox
}

// personaFit is the persona lean (0-1): aggressive boxers lean toward
// tougher opponents (ranked above them), cautious ones toward softer ones;
// neutral when either side is unranked or the traits balance.
func personaFit(c Candidate, in Input) float64 {
	if in.MyRank == 0 || c.Rank == 0 {
		return 0.5
	}
	dir := -1.0
	if c.Rank < in.MyRank {
		dir = 1.0
	}
	v := 0.5 + (in.Aggression-in.Caution)/200.0*dir
	if v < 0 {
		v = 0
	}
	if v > 1 {
		v = 1
	}
	return v
}

func round6(x float64) float64 {
	return math.Round(x*1e6) / 1e6
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
