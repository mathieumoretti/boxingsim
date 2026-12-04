package ai

import (
	"errors"

	"github.com/mormm/boxing/internal/domain"
)

// Candidate is one action in a decision snapshot, with its utility score.
type Candidate struct {
	Action  string
	Utility float64
}

// Snapshot is the exact state a decision was made from. The reference
// snapshot only carries the candidate vector; the full utility engine will
// grow this (ADR-010 §5.1).
type Snapshot struct {
	Candidates []Candidate
}

// Inputs returns the deterministic "exact snapshot used" payload that is
// persisted with the decision. Map keys sort under json.Marshal, so the
// resulting JSONB is stable for a given snapshot.
func (s Snapshot) Inputs() map[string]any {
	cands := make([]any, len(s.Candidates))
	for i, c := range s.Candidates {
		cands[i] = map[string]any{"action": c.Action, "utility": c.Utility}
	}
	return map[string]any{"candidates": cands}
}

// Decision is the outcome of Decide: the chosen action plus the full
// utility vector over every candidate (the explainability payload).
type Decision struct {
	Chosen    string
	Utilities map[string]float64
}

// ErrNoCandidates is returned by Decide when the snapshot has no candidates.
var ErrNoCandidates = errors.New("ai: no candidate actions")

// Decide is the reference AI decision: the highest-utility candidate wins;
// a tie among top scorers is broken with the seeded RNG. Pure — a function
// of (snapshot, rng state) only; no I/O, no wall clock.
func Decide(s Snapshot, rng *Rng) (Decision, error) {
	if len(s.Candidates) == 0 {
		return Decision{}, ErrNoCandidates
	}

	utilities := make(map[string]float64, len(s.Candidates))
	best := s.Candidates[0].Utility
	for _, c := range s.Candidates {
		utilities[c.Action] = c.Utility
		if c.Utility > best {
			best = c.Utility
		}
	}

	var top []Candidate
	for _, c := range s.Candidates {
		if c.Utility == best {
			top = append(top, c)
		}
	}

	decision := Decision{Utilities: utilities}
	if len(top) == 1 {
		decision.Chosen = top[0].Action
	} else {
		decision.Chosen = top[rng.Pick(len(top))].Action
	}
	return decision, nil
}

// DecisionRecord is the forensic row for one AI decision (ADR-010 §5.4):
// who, when (game time), which subsystem and version of its algorithm, with
// the seed and the exact inputs, so the decision is reproducible.
type DecisionRecord struct {
	BoxerID       domain.BoxerID
	DecidedAt     domain.GameTime
	Subsystem     Subsystem
	EngineVersion string
	Seed          int64
	Action        string
	Utilities     map[string]float64
	Inputs        map[string]any
}

// NewDecisionRecord deterministically assembles the forensic record: the
// seed is fixed by the ADR formula (SeedAt(boxerID, decidedAt)), the
// version by Version(subsystem), and Inputs by snapshot.Inputs(). Assembling
// through this constructor is what makes a mismatched subsystem/version pair
// impossible. It returns ErrUnknownSubsystem for an invalid subsystem.
func NewDecisionRecord(
	boxerID domain.BoxerID,
	decidedAt domain.GameTime,
	subsystem Subsystem,
	snapshot Snapshot,
	d Decision,
) (DecisionRecord, error) {
	version, err := Version(subsystem)
	if err != nil {
		return DecisionRecord{}, err
	}
	return DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     decidedAt,
		Subsystem:     subsystem,
		EngineVersion: version,
		Seed:          SeedAt(boxerID, decidedAt),
		Action:        d.Chosen,
		Utilities:     d.Utilities,
		Inputs:        snapshot.Inputs(),
	}, nil
}
