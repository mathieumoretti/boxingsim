package goals

import (
	"time"

	"github.com/mormm/boxing/internal/domain"
)

// Snapshot is the pure, serializable input to goal selection and evaluation
// (MAT-184). It carries only data the boxer owns at decision time; Select and
// Evaluate take no I/O so the same snapshot+seed always yields the same
// decision (replay/audit requirement, ADR-010 §5).
type Snapshot struct {
	BoxerID   domain.BoxerID
	Archetype string

	// Persona drives (0–100).
	Aggression float64
	Discipline float64
	Ambition   float64
	Caution    float64
	Potential  float64

	// Career record.
	Wins      int
	Losses    int
	Draws     int
	Knockouts int

	// Rank is the current overall ranking position; 0 means unranked.
	Rank int

	// Measured attributes.
	Strength float64
	Defense  float64
	Agility  float64

	// ConsecutiveWins counts the current win streak (leading wins).
	ConsecutiveWins int

	// DefeatedBoxerID is the opponent defeated in the triggering fight,
	// nil when the boxer did not win (used by rival_challenge).
	DefeatedBoxerID *int

	// RivalPool holds candidate rival ids from the seeded population; it may
	// contain the boxer's own id — Select drops it (guard).
	RivalPool []int

	// Selection bounds and max goal age.
	MinActive int
	MaxActive int
	MaxAge    time.Duration

	// Seed drives the deterministic rng (ai.NewRng).
	Seed int64

	// Now is the current game time.
	Now domain.GameTime
}
