package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
)

var (
	ErrExhausted        = errors.New("boxer is exhausted and cannot train")
	ErrForcedRestActive = errors.New("boxer is on mandatory forced rest")
	ErrFatigueOverflow  = errors.New("fatigue score would exceed maximum (100)")
	ErrForcedRecovery   = errors.New("boxer is on forced recovery from fight injuries")
)

const (
	// Fatigue increase per hour of training
	FatiguePerHour = 15.0

	// Natural fatigue decay per game day (no training)
	DailyFatigueDecay = 5.0

	// ExhaustionThreshold is re-exported from the canonical availability
	// package (MAT-191): the single source of truth for this value.
	ExhaustionThreshold = availability.ExhaustionThreshold

	// Maximum fatigue score
	MaxFatigueScore = 100.0

	// Minimum fatigue score
	MinFatigueScore = 0.0

	// Default forced rest duration in days
	DefaultForcedRestDays = 3

	// Recovery constants (MAT-154)
	HealthRestorePerRecoveryHour = 5.0  // Health restored per recovery hour
	MaxHealthRestoreInOneRest    = 30.0 // Cap health restore per rest event

	// Critical health threshold (needs medical attention)
	CriticalHealthThreshold = 30.0

	// Default forced recovery duration in hours (post-fight)
	DefaultForcedRecoveryHours = 48
)

// boxerRepository defines the interface for boxer data access
type boxerRepository interface {
	GetByID(ctx context.Context, id domain.BoxerID) (*model.Boxer, error)
	Update(ctx context.Context, boxer *model.Boxer) error
}

// FatigueService manages boxer fatigue and recovery mechanics
type FatigueService struct {
	boxerStore      boxerRepository
	worldClockModel *model.WorldClockModel
	logger          *logger.Logger
	db              *sql.DB
}

// NewFatigueService creates a new FatigueService instance
func NewFatigueService(
	boxerStore boxerRepository,
	lg *logger.Logger,
) *FatigueService {
	return &FatigueService{
		boxerStore: boxerStore,
		logger:     lg,
	}
}

// NewFatigueServiceWithWorldClock creates a new FatigueService instance with world clock support (MAT-96)
func NewFatigueServiceWithWorldClock(
	boxerStore boxerRepository,
	worldClockModel *model.WorldClockModel,
	lg *logger.Logger,
	db *sql.DB,
) *FatigueService {
	return &FatigueService{
		boxerStore:      boxerStore,
		worldClockModel: worldClockModel,
		logger:          lg,
		db:              db,
	}
}

// CalculateFatigueIncrease calculates the fatigue points gained from a training session
// Formula: duration_hours × 15
func (s *FatigueService) CalculateFatigueIncrease(durationHours float64) float64 {
	return durationHours * FatiguePerHour
}

// CheckCanTrain validates if a boxer can undergo training
// Returns (true, "") if training is allowed
// Returns (false, errorMessage) if training is blocked
func (s *FatigueService) CheckCanTrain(boxer *model.Boxer) (bool, string) {
	// Check exhaustion threshold
	if boxer.FatigueScore >= ExhaustionThreshold {
		return false, "Exhausted - needs rest"
	}

	// Check if forced rest is active
	if boxer.ForcedRestUntil != nil && time.Now().Before(*boxer.ForcedRestUntil) {
		return false, "Mandatory rest period active"
	}

	// Check if forced recovery is active (MAT-156: block training during recovery)
	if boxer.ForcedRecoveryUntil != nil && time.Now().Before(*boxer.ForcedRecoveryUntil) {
		return false, "Forced recovery from fight injuries - cannot train"
	}

	return true, ""
}

// ApplyFatigueIncrease adds fatigue points to a boxer after training
// Updates the boxer record and validates bounds
func (s *FatigueService) ApplyFatigueIncrease(ctx context.Context, boxerID domain.BoxerID, increase float64) error {
	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("boxer not found: ID=%d", boxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", boxerID, err)
	}

	newFatigue := boxer.FatigueScore + increase

	// Clamp to maximum
	if newFatigue > MaxFatigueScore {
		newFatigue = MaxFatigueScore
		s.logger.Warn("Fatigue clamped to max", "boxer_id", boxerID, "was", boxer.FatigueScore, "increase", increase)
	}

	boxer.FatigueScore = newFatigue

	if err := s.boxerStore.Update(ctx, boxer); err != nil {
		return fmt.Errorf("failed to update fatigue for boxer %d: %w", boxerID, err)
	}

	s.logger.Info("Fatigue increased", "boxer_id", boxerID, "from", boxer.FatigueScore-increase, "to", boxer.FatigueScore, "increase", increase)

	// Check if boxer reached exhaustion threshold
	if newFatigue >= ExhaustionThreshold {
		s.logger.Warn("Boxer reached exhaustion threshold", "boxer_id", boxerID, "fatigue", newFatigue, "threshold", ExhaustionThreshold)
	}

	return nil
}

// ReduceFatigue reduces fatigue points after recovery/rest
func (s *FatigueService) ReduceFatigue(ctx context.Context, boxerID domain.BoxerID, reduction float64) error {
	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("boxer not found: ID=%d", boxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", boxerID, err)
	}

	oldFatigue := boxer.FatigueScore
	newFatigue := oldFatigue - reduction

	// Clamp to minimum
	if newFatigue < MinFatigueScore {
		newFatigue = MinFatigueScore
	}

	boxer.FatigueScore = newFatigue

	if err := s.boxerStore.Update(ctx, boxer); err != nil {
		return fmt.Errorf("failed to update fatigue for boxer %d: %w", boxerID, err)
	}

	s.logger.Info("Fatigue reduced", "boxer_id", boxerID, "from", oldFatigue, "to", newFatigue, "reduction", reduction)
	return nil
}

// ApplyFatigueDecay applies daily natural fatigue decay to all boxers
// This is called by the world clock worker once per game day
func (s *FatigueService) ApplyFatigueDecay(ctx context.Context, boxerID domain.BoxerID) error {
	return s.ReduceFatigue(ctx, boxerID, DailyFatigueDecay)
}

// ScheduleForcedRest sets a forced rest period for an exhausted boxer (in days)
func (s *FatigueService) ScheduleForcedRest(ctx context.Context, boxerID domain.BoxerID, durationDays int) error {
	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("boxer not found: ID=%d", boxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", boxerID, err)
	}

	// Calculate forced rest end time
	forcedRestUntil := time.Now().AddDate(0, 0, durationDays)
	boxer.ForcedRestUntil = &forcedRestUntil

	if err := s.boxerStore.Update(ctx, boxer); err != nil {
		return fmt.Errorf("failed to schedule forced rest for boxer %d: %w", boxerID, err)
	}

	s.logger.Info("Forced rest scheduled (days)", "boxer_id", boxerID, "until", forcedRestUntil.Format(time.RFC3339), "days", durationDays)
	return nil
}

// ScheduleForcedRestHours sets a forced rest period for an exhausted boxer (in hours).
// Note: Uses real time, not game time. This is intentional because forced rest is checked
// directly by the handler against real time, not processed by the worker. For consistency
// with the rest event system, consider passing gameTime as a parameter in future refactoring.
func (s *FatigueService) ScheduleForcedRestHours(ctx context.Context, boxerID domain.BoxerID, durationHours int) error {
	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("boxer not found: ID=%d", boxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", boxerID, err)
	}

	// Calculate forced rest end time in hours (using real time - MAT-96)
	// TODO: Consider using game time for consistency with scheduled events system
	forcedRestUntil := time.Now().Add(time.Duration(durationHours) * time.Hour)
	boxer.ForcedRestUntil = &forcedRestUntil

	if err := s.boxerStore.Update(ctx, boxer); err != nil {
		return fmt.Errorf("failed to schedule forced rest for boxer %d: %w", boxerID, err)
	}

	s.logger.Info("Forced rest scheduled (hours)", "boxer_id", boxerID, "until", forcedRestUntil.Format(time.RFC3339), "hours", durationHours)
	return nil
}

// ClearForcedRest removes the forced rest restriction from a boxer
func (s *FatigueService) ClearForcedRest(ctx context.Context, boxerID domain.BoxerID) error {
	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("boxer not found: ID=%d", boxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", boxerID, err)
	}

	if boxer.ForcedRestUntil == nil {
		s.logger.Debug("No forced rest active", "boxer_id", boxerID)
		return nil
	}

	boxer.ForcedRestUntil = nil

	if err := s.boxerStore.Update(ctx, boxer); err != nil {
		return fmt.Errorf("failed to clear forced rest for boxer %d: %w", boxerID, err)
	}

	s.logger.Info("Forced rest cleared", "boxer_id", boxerID)
	return nil
}

// CheckExhaustionThreshold returns true if boxer is at or above exhaustion threshold
func (s *FatigueService) CheckExhaustionThreshold(boxer *model.Boxer) bool {
	return boxer.FatigueScore >= ExhaustionThreshold
}

// IsOnForcedRest returns true if boxer currently has an active forced rest period
func (s *FatigueService) IsOnForcedRest(boxer *model.Boxer) bool {
	if boxer.ForcedRestUntil == nil {
		return false
	}
	return time.Now().Before(*boxer.ForcedRestUntil)
}

// GetRecoveryBenefits returns the energy recovery, fatigue reduction, and stat decay risk for a given rest duration in hours.
type RecoveryBenefits struct {
	EnergyRecoveryPercent float64 `json:"energy_recovery_percent"` // Percentage of max energy restored (50-100)
	FatigueReduction      float64 `json:"fatigue_reduction"`       // Fatigue points reduced
	StatDecayRisk         float64 `json:"stat_decay_risk"`         // Percentage stat decay if any (0 for short rests)
}

func (s *FatigueService) GetRecoveryBenefits(restHours int) RecoveryBenefits {
	switch {
	case restHours == 1:
		return RecoveryBenefits{
			EnergyRecoveryPercent: 50.0,
			FatigueReduction:      20.0,
			StatDecayRisk:         0.0,
		}
	case restHours == 2:
		return RecoveryBenefits{
			EnergyRecoveryPercent: 80.0,
			FatigueReduction:      40.0,
			StatDecayRisk:         0.0,
		}
	case restHours >= 3 && restHours < 7:
		return RecoveryBenefits{
			EnergyRecoveryPercent: 100.0,
			FatigueReduction:      60.0,
			StatDecayRisk:         0.0,
		}
	case restHours >= 7:
		return RecoveryBenefits{
			EnergyRecoveryPercent: 100.0,
			FatigueReduction:      100.0,
			StatDecayRisk:         5.0, // Long rest causes minor stat decay
		}
	default:
		return RecoveryBenefits{
			EnergyRecoveryPercent: 0.0,
			FatigueReduction:      0.0,
			StatDecayRisk:         0.0,
		}
	}
}

// ApplyRecovery applies recovery benefits based on rest duration in hours to a boxer.
func (s *FatigueService) ApplyRecovery(ctx context.Context, boxerID domain.BoxerID, restHours int) error {
	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("boxer not found: ID=%d", boxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", boxerID, err)
	}

	benefits := s.GetRecoveryBenefits(restHours)

	// Store old values for logging
	oldEnergy := boxer.Energy
	oldFatigue := boxer.FatigueScore
	oldStrength := boxer.Strength
	oldDefense := boxer.Defense
	oldAgility := boxer.Agility

	// Apply energy recovery (cap at 100)
	newEnergy := math.Min(boxer.Energy+benefits.EnergyRecoveryPercent, 100.0)

	// Apply fatigue reduction (clamped to minimum)
	newFatigue := oldFatigue - benefits.FatigueReduction
	if newFatigue < MinFatigueScore {
		newFatigue = MinFatigueScore
	}

	// Apply stat decay for long rests (7+ hours)
	var newStrength, newDefense, newAgility float64
	if benefits.StatDecayRisk > 0 {
		decayFactor := 1.0 - (benefits.StatDecayRisk / 100.0)
		newStrength = oldStrength * decayFactor
		newDefense = oldDefense * decayFactor
		newAgility = oldAgility * decayFactor

		s.logger.Info("Stat decay applied after rest",
			"boxer_id", boxerID,
			"rest_hours", restHours,
			"strength_from", oldStrength, "strength_to", newStrength,
			"defense_from", oldDefense, "defense_to", newDefense,
			"agility_from", oldAgility, "agility_to", newAgility)
	} else {
		newStrength = oldStrength
		newDefense = oldDefense
		newAgility = oldAgility
	}

	// Apply all changes to boxer in-memory
	boxer.Energy = newEnergy
	boxer.FatigueScore = newFatigue
	boxer.Strength = newStrength
	boxer.Defense = newDefense
	boxer.Agility = newAgility

	// Single database update with all fields
	if err := s.boxerStore.Update(ctx, boxer); err != nil {
		return fmt.Errorf("failed to update boxer %d after recovery: %w", boxerID, err)
	}

	s.logger.Info("Recovery applied",
		"boxer_id", boxerID,
		"rest_hours", restHours,
		"energy_from", oldEnergy, "energy_to", newEnergy,
		"fatigue_from", oldFatigue, "fatigue_to", newFatigue,
		"fatigue_reduction", benefits.FatigueReduction,
		"stat_decay_pct", benefits.StatDecayRisk)

	// Check if forced rest period should be cleared
	if s.IsOnForcedRest(boxer) && boxer.FatigueScore < ExhaustionThreshold {
		if err := s.ClearForcedRest(ctx, boxerID); err != nil {
			s.logger.Warn("Failed to clear forced rest", "boxer_id", boxerID, "error", err)
		}
	}

	return nil
}
