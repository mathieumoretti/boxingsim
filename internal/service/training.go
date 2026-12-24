package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/mormm/boxing/internal/development"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

var (
	ErrTrainingNotFound     = errors.New("training session not found")
	ErrTrainingNotPending   = errors.New("training session is not in pending status")
	ErrInsufficientEnergy   = errors.New("insufficient energy to complete training")
	ErrTrainingTypeNotFound = errors.New("training type not found")
)

// TrainingService orchestrates training session completion logic
type TrainingService struct {
	boxerStore           *store.BoxerStore
	trainingTypeStore    *store.TrainingTypeStore
	trainingSessionStore *store.TrainingSessionStore
	scheduledEventStore  *store.ScheduledEventStore
	fatigueService       *FatigueService
	recoveryService      *RecoveryService
	progressionService   *ProgressionService
	worldClockModel      *model.WorldClockModel
	logger               *logger.Logger
	db                   *sql.DB
}

// NewTrainingService creates a new TrainingService instance
func NewTrainingService(
	boxerStore *store.BoxerStore,
	trainingTypeStore *store.TrainingTypeStore,
	trainingSessionStore *store.TrainingSessionStore,
	scheduledEventStore *store.ScheduledEventStore,
	fatigueService *FatigueService,
	progressionService *ProgressionService,
	worldClockModel *model.WorldClockModel,
	lg *logger.Logger,
	db *sql.DB,
) *TrainingService {
	return &TrainingService{
		boxerStore:           boxerStore,
		trainingTypeStore:    trainingTypeStore,
		trainingSessionStore: trainingSessionStore,
		scheduledEventStore:  scheduledEventStore,
		fatigueService:       fatigueService,
		progressionService:   progressionService,
		worldClockModel:      worldClockModel,
		logger:               lg,
		db:                   db,
	}
}

// SetRecoveryService injects the RecoveryService used by the shared rest
// primitive (ScheduleRest). Setter-based so the existing NewTrainingService
// call sites (including tests that don't wire a recovery service) stay unchanged.
func (s *TrainingService) SetRecoveryService(rs *RecoveryService) {
	s.recoveryService = rs
}

// CompleteTrainingSession completes a pending training session using database transactions.
// Uses SELECT FOR UPDATE to prevent concurrent modifications and ensures atomic updates:
// 1. Locks the training session and boxer rows
// 2. Validates session is pending and boxer has sufficient energy
// 3. Deducts energy cost and applies stat gains atomically
// 4. Marks training session as completed within same transaction
// All operations either succeed together or rollback on error (no partial state).
func (s *TrainingService) CompleteTrainingSession(ctx context.Context, sessionID int) error {
	// Begin transaction with serializable isolation for maximum consistency
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback() // Safe to call even after Commit; only rolls back if not committed
	}()

	// Step 1: Lock and fetch training session (prevents concurrent completion of same session)
	session, err := s.trainingSessionStore.GetByIDWithLockTx(ctx, tx, domain.TrainingSessionID(sessionID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: ID=%d", ErrTrainingNotFound, sessionID)
		}
		return fmt.Errorf("failed to fetch training session %d: %w", sessionID, err)
	}

	if session.Status != model.TrainingSessionPending {
		return fmt.Errorf("%w: current status is %q", ErrTrainingNotPending, session.Status)
	}

	// Step 2: Lock boxer row (prevents concurrent training/fights on same boxer)
	boxer, err := s.boxerStore.GetByIDWithLockTx(ctx, tx, domain.BoxerID(session.BoxerID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("boxer not found: ID=%d", session.BoxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", session.BoxerID, err)
	}

	// Step 3: Fetch training type to calculate energy cost (no lock needed - reference data)
	trainingType, err := s.trainingTypeStore.GetByID(ctx, domain.TrainingTypeID(session.TrainingTypeID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: ID=%d", ErrTrainingTypeNotFound, session.TrainingTypeID)
		}
		return fmt.Errorf("failed to fetch training type %d: %w", session.TrainingTypeID, err)
	}

	// Step 4: Calculate energy cost (energy_cost is per hour in training_types table)
	energyCost := float64(trainingType.EnergyCost) * session.DurationHours

	// Validate boxer has sufficient energy (defensive check - handler should have validated at creation)
	if boxer.Energy < energyCost {
		return fmt.Errorf("%w: boxer has %.1f energy but training costs %.1f",
			ErrInsufficientEnergy, boxer.Energy, energyCost)
	}

	// Step 5: Apply progression-aware stat gains (MAT-22) - modifies boxer in memory only
	boxer.Energy -= energyCost // Deduct energy cost

	if s.progressionService != nil {
		// Calculate effective gains with diminishing returns and fatigue modifier
		effectiveGains := s.progressionService.CalculateEffectiveGains(
			boxer,
			session.PlannedStrengthGain,
			session.PlannedDefenseGain,
			session.PlannedAgilityGain,
			session.DurationHours,
		)

		// Apply effective stat gains (clamped to [0,100] so a maxed stat
		// cannot overflow past the chk_boxer_* cap on completion)
		boxer.Strength = development.ClampStat(boxer.Strength, effectiveGains.Strength)
		boxer.Defense = development.ClampStat(boxer.Defense, effectiveGains.Defense)
		boxer.Agility = development.ClampStat(boxer.Agility, effectiveGains.Agility)

		// Add experience points
		boxer.Experience += effectiveGains.XP

		// Check for level up
		levelsGained := s.progressionService.ApplyLevelUp(boxer)
		if levelsGained > 0 {
			s.logger.Info("Boxer gained level(s) after training",
				"boxer_id", boxer.ID, "levels_gained", levelsGained, "session_id", session.ID)
		}

		s.logger.Info("Training completed",
			"session_id", session.ID,
			"boxer_id", boxer.ID,
			"energy_cost", energyCost,
			"str_gain", effectiveGains.Strength,
			"str_planned", session.PlannedStrengthGain,
			"def_gain", effectiveGains.Defense,
			"def_planned", session.PlannedDefenseGain,
			"agi_gain", effectiveGains.Agility,
			"agi_planned", session.PlannedAgilityGain,
			"xp_gained", effectiveGains.XP,
			"fatigue_mult", effectiveGains.FatigueMultiplier)
	} else {
		// Fallback to linear gains if progression service not available
		boxer.Strength = development.ClampStat(boxer.Strength, session.PlannedStrengthGain)
		boxer.Defense = development.ClampStat(boxer.Defense, session.PlannedDefenseGain)
		boxer.Agility = development.ClampStat(boxer.Agility, session.PlannedAgilityGain)

		s.logger.Info("Training completed (no progression)",
			"session_id", session.ID,
			"boxer_id", boxer.ID,
			"energy_cost", energyCost,
			"str_gain", session.PlannedStrengthGain,
			"def_gain", session.PlannedDefenseGain,
			"agi_gain", session.PlannedAgilityGain)
	}

	// Ensure energy doesn't go negative (safety check)
	if boxer.Energy < 0 {
		boxer.Energy = 0
	}

	// Step 6: Update boxer in database within transaction
	if err := s.boxerStore.UpdateTx(ctx, tx, boxer); err != nil {
		return fmt.Errorf("failed to update boxer %d after training: %w", boxer.ID, err)
	}

	// Step 7: Mark training session as completed within transaction (atomic with boxer update)
	if err := s.trainingSessionStore.MarkAsCompletedTx(ctx, tx, domain.TrainingSessionID(sessionID)); err != nil {
		return fmt.Errorf("failed to mark training session %d as completed: %w", sessionID, err)
	}

	// Commit the entire transaction - all updates happen atomically
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}

	// Step 8: Apply fatigue increase from training (duration_hours × 15)
	// This is outside the transaction as it's a separate concern and shouldn't block training completion
	if s.fatigueService != nil {
		fatigueIncrease := s.fatigueService.CalculateFatigueIncrease(session.DurationHours)
		if err := s.fatigueService.ApplyFatigueIncrease(ctx, domain.BoxerID(boxer.ID), fatigueIncrease); err != nil {
			s.logger.Error("Failed to apply fatigue after training", "session_id", sessionID, "error", err)
			// Note: Training was completed but fatigue not tracked; log and continue
		}
	}

	// Step 9: Schedule automatic rest period based on fatigue (MAT-86)
	// This is also outside the transaction as it's a side effect that shouldn't block training completion
	if s.fatigueService != nil && s.scheduledEventStore != nil {
		// Get updated boxer state after fatigue increase
		updatedBoxer, err := s.boxerStore.GetByID(ctx, domain.BoxerID(boxer.ID))
		if err != nil {
			s.logger.Error("Failed to fetch boxer for rest scheduling", "error", err)
			// Don't fail training completion due to rest scheduling
		} else {
			// Calculate rest duration in hours: ceil(duration/2) with fatigue multiplier
			baseRestHours := int(math.Ceil(session.DurationHours / 2.0))
			fatigueMultiplier := math.Max(1.0, updatedBoxer.FatigueScore/60.0)
			finalRestHours := int(math.Ceil(float64(baseRestHours) * fatigueMultiplier))

			// Check if forced rest needed (exhaustion threshold = 80)
			needsForcedRest := updatedBoxer.FatigueScore >= ExhaustionThreshold

			// Get current game time for scheduling rest event (MAT-96)
			// Using game time ensures rest events are scheduled in the game timeline,
			// not real time - this allows the worker to find and process them correctly
			gameTime, err := s.worldClockModel.GetCurrentGameTime(ctx, s.db)
			if err != nil {
				s.logger.Warn("Failed to get current game time for rest scheduling, using real time", "error", err)
				gameTime = time.Now()
			}

			// Calculate rest end time in game time (hours from game_time)
			restEndTime := gameTime.Add(time.Duration(finalRestHours) * time.Hour)

			// Extra context merged on top of the shared primitive's rest_hours key.
			extraData := map[string]any{
				"forced_rest": needsForcedRest,
				"training_id": session.ID,
			}

			var scheduleErr error
			if s.recoveryService != nil {
				// Shared rest primitive (MAT-186): auto-commit path.
				scheduleErr = s.recoveryService.ScheduleRest(ctx, domain.BoxerID(boxer.ID), finalRestHours, restEndTime, extraData)
			} else {
				// Fallback for wiring without a RecoveryService (legacy / tests).
				eventData, merr := json.Marshal(map[string]any{
					"rest_hours":  finalRestHours,
					"forced_rest": needsForcedRest,
					"training_id": session.ID,
				})
				if merr != nil {
					scheduleErr = merr
				} else {
					restEvent := &model.ScheduledEvent{
						BoxerID:   boxer.ID,
						EventType: model.EventTypeRest,
						EventTime: restEndTime,
						EventData: eventData,
					}
					scheduleErr = s.scheduledEventStore.Create(ctx, restEvent)
				}
			}

			if scheduleErr != nil {
				s.logger.Error("Failed to schedule rest event after training", "session_id", session.ID, "error", scheduleErr)
			} else {
				s.logger.Info("Rest period scheduled",
					"boxer_id", boxer.ID,
					"rest_hours", finalRestHours,
					"rest_end", restEndTime,
					"forced_rest", needsForcedRest)

				// If forced rest needed, update boxer.ForcedRestUntil
				if needsForcedRest {
					if err := s.fatigueService.ScheduleForcedRestHours(ctx, domain.BoxerID(boxer.ID), finalRestHours); err != nil {
						s.logger.Error("Failed to schedule forced rest", "boxer_id", boxer.ID, "error", err)
					}
				}
			}
		}
	}

	s.logger.Info("Training completed",
		"session_id", session.ID,
		"boxer_id", boxer.ID,
		"energy_cost", energyCost,
		"strength_gain", session.PlannedStrengthGain,
		"defense_gain", session.PlannedDefenseGain,
		"agility_gain", session.PlannedAgilityGain)

	return nil
}

// CompleteAllDueTrainingSessions processes all pending training sessions that are due for completion.
// A session is "due" when its scheduled_completion_time <= current_game_time.
// This method is called by the world clock worker to batch-process training completions.
func (s *TrainingService) CompleteAllDueTrainingSessions(ctx context.Context, db *sql.DB) (int, int, error) {
	// For backward compatibility, this method accepts a db parameter but doesn't use it
	// The stores have their own database connections

	// Get current game time to check which sessions are due
	gameTime, err := s.worldClockModel.GetCurrentGameTime(ctx, db)
	if err != nil {
		s.logger.Warn("Failed to get current game time, using real time", "error", err)
		gameTime = time.Now()
	}

	// Get all pending training sessions
	sessions, err := s.trainingSessionStore.GetAllPending(ctx)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to fetch pending training sessions: %w", err)
	}

	if len(sessions) == 0 {
		return 0, 0, nil
	}

	s.logger.Info("Checking pending training sessions", "count", len(sessions), "game_time", gameTime.Format("2006-01-02 15:04:05"))

	var completedCount int
	var failedCount int
	var notDueCount int

	for _, session := range sessions {
		// Check if session is due for completion (scheduled_completion_time <= game_time)
		if session.ScheduledCompletionTime == nil || session.ScheduledCompletionTime.Before(gameTime) || session.ScheduledCompletionTime.Equal(gameTime) {
			// Session is due - complete it
			if err := s.CompleteTrainingSession(ctx, session.ID); err != nil {
				if errors.Is(err, ErrInsufficientEnergy) {
					// Unpayable: the session costs more energy than the boxer has, so
					// it can never complete. Cancel it instead of retrying on every
					// poll (R5 zombie fix).
					if cerr := s.trainingSessionStore.MarkAsCancelled(ctx, domain.TrainingSessionID(session.ID)); cerr != nil {
						s.logger.Error("Failed to cancel unpayable training session", "session_id", session.ID, "error", cerr)
						failedCount++
					} else {
						s.logger.Info("Cancelled unpayable training session (insufficient energy)", "session_id", session.ID, "boxer_id", session.BoxerID)
					}
					continue
				}
				s.logger.Error("Failed to complete training session", "session_id", session.ID, "error", err)
				failedCount++
			} else {
				completedCount++
			}
		} else {
			// Session is not due yet - skip it
			notDueCount++
		}
	}

	if completedCount > 0 {
		s.logger.Info("Completed training sessions", "completed", completedCount, "failed", failedCount, "not_due", notDueCount)
	}

	return completedCount, failedCount, nil
}

// CompleteTrainingForBoxer completes all pending training sessions for a specific boxer.
// This is useful for manual control panel (development/testing).
func (s *TrainingService) CompleteTrainingForBoxer(ctx context.Context, boxerID int) (int, int, error) {
	// Fetch pending training sessions for the specific boxer
	sessions, err := s.trainingSessionStore.GetPendingByBoxerID(ctx, domain.BoxerID(boxerID))
	if err != nil {
		return 0, 0, fmt.Errorf("failed to fetch pending training sessions for boxer %d: %w", boxerID, err)
	}

	if len(sessions) == 0 {
		return 0, 0, nil
	}

	s.logger.Info("Processing pending training sessions", "count", len(sessions), "boxer_id", boxerID)

	var completedCount int
	var failedCount int

	for _, session := range sessions {
		if err := s.CompleteTrainingSession(ctx, session.ID); err != nil {
			s.logger.Error("Failed to complete training session", "session_id", session.ID, "boxer_id", boxerID, "error", err)
			failedCount++
		} else {
			completedCount++
		}
	}

	if completedCount > 0 {
		s.logger.Info("Completed training sessions for boxer", "completed", completedCount, "boxer_id", boxerID, "failed", failedCount)
	}

	return completedCount, failedCount, nil
}

// CreateTrainingSession creates a new training session with scheduled completion time calculation.
// This method is called by the handler when scheduling training for a boxer.
func (s *TrainingService) CreateTrainingSession(
	ctx context.Context,
	boxerID int,
	trainingTypeID int,
	durationHours float64,
	plannedStrengthGain float64,
	plannedDefenseGain float64,
	plannedAgilityGain float64,
) (*model.TrainingSession, error) {
	// Get current game time from world clock to calculate scheduled completion time
	gameTime, err := s.worldClockModel.GetCurrentGameTime(ctx, s.db)
	if err != nil {
		s.logger.Warn("Failed to get current game time, using real time", "error", err)
		gameTime = time.Now()
	}

	// Calculate scheduled completion time: game_time + duration_hours
	completionTime := gameTime.Add(time.Duration(durationHours * float64(time.Hour)))

	session := &model.TrainingSession{
		BoxerID:                 boxerID,
		TrainingTypeID:          trainingTypeID,
		DurationHours:           durationHours,
		PlannedStrengthGain:     plannedStrengthGain,
		PlannedDefenseGain:      plannedDefenseGain,
		PlannedAgilityGain:      plannedAgilityGain,
		ScheduledCompletionTime: &completionTime,
		Status:                  model.TrainingSessionPending,
	}

	if err := s.trainingSessionStore.Create(ctx, session); err != nil {
		return nil, fmt.Errorf("failed to create training session: %w", err)
	}

	s.logger.Info("Training session created",
		"id", session.ID,
		"boxer_id", boxerID,
		"duration_hours", durationHours,
		"completion_time", completionTime)

	return session, nil
}
