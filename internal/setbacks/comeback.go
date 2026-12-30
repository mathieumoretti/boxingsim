package setbacks

// Comeback bounds (spec §4, MAT-198). The gate is deterministic: every bound
// must hold for a boxer to re-adopt an ambition goal.
const (
	ComebackMinPotential = 65
	ComebackMaxAge       = 34
	ComebackRankDrop     = 10
)

// ComebackInput is the closed set of facts the comeback gate depends on. The
// service computes HasPriorAmbitionGoal via GoalStore.HasResolvedRankGoalBelow;
// the pure engine takes only the bool.
type ComebackInput struct {
	Potential            float64
	Age                  int
	CurrentRank          int // power-score rank; 0 = unranked
	PeakRank             int // personas.peak_rank; 0 = unknown → bound fails closed
	HasPriorAmbitionGoal bool
}

// CanComeback reports whether the comeback gate passes. An unknown peak (0)
// fails closed: without a historical peak the "worse than peak by N" bound is
// meaningless. A current rank of 0 (unranked) with a known peak counts as worse
// than the peak by an infinite margin, so the drop check passes — the boxer has
// fallen out of the rankings entirely, which is the strongest decline signal.
func CanComeback(in ComebackInput) bool {
	if in.Potential < ComebackMinPotential {
		return false
	}
	if in.Age >= ComebackMaxAge {
		return false
	}
	if in.PeakRank <= 0 {
		return false // unknown peak: fail closed
	}
	if !in.HasPriorAmbitionGoal {
		return false
	}
	drop := in.CurrentRank - in.PeakRank
	if in.CurrentRank == 0 {
		drop = 1 << 30 // unranked with a known peak: infinite drop
	}
	return drop >= ComebackRankDrop
}
