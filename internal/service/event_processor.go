package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

var (
	ErrEventNotProcessed = errors.New("event was not processed")
	ErrBoxerNotFound     = errors.New("boxer not found")
	ErrInvalidEventData  = errors.New("invalid event data")
	ErrUnknownEventType  = errors.New("unknown event type")
	ErrFightNotFound     = errors.New("fight not found")
)

// EventProcessor handles the processing of scheduled events for boxers.
// It follows the same pattern as FightService with proper error wrapping and contextual logging.
type EventProcessor struct {
	eventStore      *store.ScheduledEventStore
	boxerStore      *store.BoxerStore
	fightService    *fight.FightService
	fatigueService  *FatigueService
	recoveryService *RecoveryService // MAT-154: For health restoration during recovery events
	logger          logger.Logger

	developmentSvc *DevelopmentService // MAT-183: periodic AI boxer growth/decline
	goalSvc        *GoalService        // MAT-184: post-fight AI career-goal evaluation
	conditionSvc   *ConditionService   // MAT-186: autonomous AI train/rest/idle decisions
	retirementSvc  *RetirementService  // MAT-187: AI career termination (age/streak/goal/burnout)
}

// SetDevelopmentService injects the MAT-183 development service (optional:
// development events are only reachable when a worker has wired it in).
func (p *EventProcessor) SetDevelopmentService(s *DevelopmentService) {
	p.developmentSvc = s
}

// SetGoalService injects the MAT-184 goal service (optional: post-fight goal
// processing is a no-op when a worker has not wired it in).
func (p *EventProcessor) SetGoalService(s *GoalService) {
	p.goalSvc = s
}

// SetConditionService injects the MAT-186 condition service (optional:
// 'condition' events fail loudly when a worker has not wired it in).
func (p *EventProcessor) SetConditionService(s *ConditionService) {
	p.conditionSvc = s
}

// SetRetirementService injects the MAT-187 retirement service (optional: when
// a worker has not wired it in, development events are handled by the
// development service alone and no AI boxer ever retires).
func (p *EventProcessor) SetRetirementService(s *RetirementService) {
	p.retirementSvc = s
}

// NewEventProcessor creates a new EventProcessor instance.
func NewEventProcessor(
	eventStore *store.ScheduledEventStore,
	boxerStore *store.BoxerStore,
	fightService *fight.FightService,
	fatigueService *FatigueService,
	recoveryService *RecoveryService, // MAT-154: Inject recovery service for health restoration
	lg logger.Logger,
) *EventProcessor {
	return &EventProcessor{
		eventStore:      eventStore,
		boxerStore:      boxerStore,
		fightService:    fightService,
		fatigueService:  fatigueService,
		recoveryService: recoveryService, // MAT-154
		logger:          lg,
	}
}

// ProcessScheduledEvent processes a single scheduled event based on its type.
// It applies the appropriate handler and marks the event as processed upon success.
// Implements state machine: pending -> processing -> completed/failed
func (p *EventProcessor) ProcessScheduledEvent(ctx context.Context, event *model.ScheduledEvent) error {
	startTime := time.Now()

	p.logger.Info("Event state transition", "event_id", event.ID, "from", event.Status, "to", "processing")

	// Mark event as processing for crash recovery tracking
	if err := p.eventStore.MarkAsProcessing(ctx, domain.ScheduledEventID(event.ID)); err != nil {
		if errors.Is(err, store.ErrAlreadyProcessed) {
			p.logger.Warn("Event already processed or failed", "event_id", event.ID, "status", event.Status)
			return nil // Idempotent: event was already handled
		}
		p.logger.Error("Failed to mark event as processing", "event_id", event.ID, "error", err)
		return fmt.Errorf("failed to mark event as processing: %w", err)
	}

	var processErr error
	switch event.EventType {
	case model.EventTypeTraining:
		processErr = p.processTrainingComplete(ctx, event)
	case model.EventTypeRest:
		processErr = p.processRecovery(ctx, event)
	case model.EventTypeFightSimulate:
		processErr = p.processFightSimulate(ctx, event)
	case model.EventTypeCompetition:
		processErr = p.processCompetition(ctx, event)
	case model.EventTypeDevelopment:
		processErr = p.handleDevelopment(ctx, event)
	case model.EventTypeCondition:
		if p.conditionSvc == nil {
			processErr = fmt.Errorf("%w: condition service not initialized", ErrUnknownEventType)
		} else {
			processErr = p.conditionSvc.ProcessEvent(ctx, event)
		}
	default:
		processErr = fmt.Errorf("%w: %q", ErrUnknownEventType, event.EventType)
	}

	processingDuration := time.Since(startTime)

	if processErr != nil {
		p.logger.Error("Event processing failed",
			"event_id", event.ID,
			"type", event.EventType,
			"boxer_id", event.BoxerID,
			"duration_ms", processingDuration.Milliseconds(),
			"error", processErr)

		// Mark as failed with error message for visibility
		if err := p.eventStore.MarkAsFailed(ctx, domain.ScheduledEventID(event.ID), processErr.Error()); err != nil {
			if !errors.Is(err, store.ErrAlreadyProcessed) {
				p.logger.Error("Failed to mark event as failed", "event_id", event.ID, "error", err)
			}
		}

		p.logger.Info("Event state transition", "event_id", event.ID, "from", "processing", "to", "failed", "duration_ms", processingDuration.Milliseconds())
		return processErr
	}

	// Mark event as completed only after successful handling (idempotent)
	if err := p.eventStore.MarkAsCompleted(ctx, domain.ScheduledEventID(event.ID)); err != nil {
		if errors.Is(err, store.ErrAlreadyProcessed) {
			p.logger.Info("Event already marked as completed", "event_id", event.ID)
			return nil
		}
		p.logger.Error("Failed to mark event as completed", "event_id", event.ID, "error", err)
		return fmt.Errorf("failed to mark event as completed: %w", err)
	}

	p.logger.Info("Event state transition", "event_id", event.ID, "from", "processing", "to", "completed", "duration_ms", processingDuration.Milliseconds())
	p.logger.Info("Event processed successfully",
		"event_id", event.ID,
		"type", event.EventType,
		"boxer_id", event.BoxerID,
		"duration_ms", processingDuration.Milliseconds())
	return nil
}

// handleDevelopment processes a MAT-183 development event, first checking
// MAT-187 retirement: if the boxer retires as a result of this anchor, the
// development growth is skipped entirely (the retirement transaction already
// cancelled the boxer's future AI-scheduling chain). Otherwise it applies the
// usual development growth.
func (p *EventProcessor) handleDevelopment(ctx context.Context, event *model.ScheduledEvent) error {
	if p.retirementSvc != nil {
		retired, err := p.retirementSvc.ProcessEvent(ctx, event)
		if err != nil {
			return err
		}
		if retired {
			p.logger.Info("Boxer retired; development skipped", "event_id", event.ID, "boxer_id", event.BoxerID)
			return nil
		}
	}
	if p.developmentSvc == nil {
		return fmt.Errorf("%w: development service not initialized", ErrUnknownEventType)
	}
	return p.developmentSvc.ProcessEvent(ctx, event)
}

// processTrainingComplete handles training completion events.
// It applies stat gains based on the training data (strength_gain, defense_gain, agility_gain).
func (p *EventProcessor) processTrainingComplete(ctx context.Context, event *model.ScheduledEvent) error {
	p.logger.Info("Processing training event", "event_id", event.ID, "boxer_id", event.BoxerID)

	// Unmarshal training data
	var data map[string]any
	if len(event.EventData) > 0 {
		if err := json.Unmarshal(event.EventData, &data); err != nil {
			return fmt.Errorf("%w: failed to unmarshal training data: %w", ErrInvalidEventData, err)
		}
	}

	// Extract stat gains from data (with defaults)
	strengthGain := getFloatField(data, "strength_gain", 0.0)
	defenseGain := getFloatField(data, "defense_gain", 0.0)
	agilityGain := getFloatField(data, "agility_gain", 0.0)

	// Fetch boxer
	boxer, err := p.boxerStore.GetByID(ctx, domain.BoxerID(event.BoxerID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: ID=%d", ErrBoxerNotFound, event.BoxerID)
		}
		return fmt.Errorf("failed to fetch boxer %d: %w", event.BoxerID, err)
	}

	// Apply stat gains
	boxer.Strength += strengthGain
	boxer.Defense += defenseGain
	boxer.Agility += agilityGain

	// Update boxer in database
	if err := p.boxerStore.Update(ctx, boxer); err != nil {
		return fmt.Errorf("failed to update boxer %d after training: %w", boxer.ID, err)
	}

	p.logger.Info("Training applied to boxer",
		"boxer_id", boxer.ID,
		"strength_gain", strengthGain,
		"defense_gain", defenseGain,
		"agility_gain", agilityGain)
	return nil
}

// processRecovery handles rest/recovery events (MAT-154).
// It applies health restoration via RecoveryService and delegates to FatigueService for fatigue decay.
func (p *EventProcessor) processRecovery(ctx context.Context, event *model.ScheduledEvent) error {
	p.logger.Info("Processing recovery event", "event_id", event.ID, "boxer_id", event.BoxerID)

	// Unmarshal recovery data with defensive null/empty check
	var data map[string]any
	if len(event.EventData) > 0 {
		// Log the raw bytes for debugging unmarshal issues
		p.logger.Info("Recovery event data",
			"event_id", event.ID,
			"raw_data", string(event.EventData),
			"data_length", len(event.EventData))
		if err := json.Unmarshal(event.EventData, &data); err != nil {
			p.logger.Error("JSON unmarshal failed", "event_id", event.ID, "raw_data", string(event.EventData), "error", err)
			return fmt.Errorf("%w: failed to unmarshal recovery data: %w (raw=%q)", ErrInvalidEventData, err, string(event.EventData))
		}
	} else {
		p.logger.Info("Event has empty EventData, using defaults", "event_id", event.ID)
		data = map[string]any{} // Empty map, not nil
	}

	// Extract rest duration from event data (default to 1 hour if not specified)
	restHours := getIntField(data, "rest_hours", 1)

	// MAT-154: Apply health restoration during recovery rest events
	if p.recoveryService != nil {
		if err := p.recoveryService.ApplyHealthRestoration(ctx, domain.BoxerID(event.BoxerID), restHours); err != nil {
			return fmt.Errorf("failed to apply health restoration for boxer %d: %w", event.BoxerID, err)
		}
		p.logger.Info("Health restoration applied", "boxer_id", event.BoxerID, "rest_hours", restHours)
	} else {
		p.logger.Warn("RecoveryService not initialized, skipping health restoration", "event_id", event.ID)
	}

	// Delegate to FatigueService for fatigue decay (existing behavior preserved)
	if p.fatigueService != nil {
		if err := p.fatigueService.ApplyRecovery(ctx, domain.BoxerID(event.BoxerID), restHours); err != nil {
			return fmt.Errorf("failed to apply fatigue recovery for boxer %d: %w", event.BoxerID, err)
		}
	} else {
		p.logger.Warn("FatigueService not initialized, skipping fatigue recovery", "event_id", event.ID)
	}

	p.logger.Info("Recovery processing complete", "boxer_id", event.BoxerID, "rest_hours", restHours)
	return nil
}

// processCompetition handles competition events.
// Currently a placeholder for future fight/competition processing.
func (p *EventProcessor) processCompetition(ctx context.Context, event *model.ScheduledEvent) error {
	_ = ctx // Unused for now, will be used when competition logic is implemented
	p.logger.Info("Competition event received (not yet implemented)", "boxer_id", event.BoxerID)
	return nil
}

// processFightSimulate handles fight simulation events.
// It extracts the fight_id from event data and delegates to FightService.SimulateFight.
func (p *EventProcessor) processFightSimulate(ctx context.Context, event *model.ScheduledEvent) error {
	p.logger.Info("Starting fight simulation", "event_id", event.ID, "boxer_id", event.BoxerID)

	// Unmarshal fight event data
	var data map[string]any
	if len(event.EventData) > 0 {
		p.logger.Info("Event data received",
			"event_id", event.ID,
			"raw_data", string(event.EventData),
			"data_length", len(event.EventData))
		if err := json.Unmarshal(event.EventData, &data); err != nil {
			p.logger.Error("JSON unmarshal failed", "event_id", event.ID, "error", err)
			return fmt.Errorf("%w: failed to unmarshal fight event data: %w", ErrInvalidEventData, err)
		}
		p.logger.Info("Event data parsed", "event_id", event.ID, "parsed_data", data)
	} else {
		p.logger.Warn("Event has empty EventData", "event_id", event.ID)
		data = map[string]any{}
	}

	// Extract fight_id from data
	fightID := getIntField(data, "fight_id", 0)
	p.logger.Info("Extracted fight_id", "event_id", event.ID, "fight_id", fightID)
	if fightID <= 0 {
		return fmt.Errorf("%w: invalid fight_id in event data (got %d)", ErrFightNotFound, fightID)
	}

	// Check if fight service is initialized
	if p.fightService == nil {
		p.logger.Error("fightService is nil")
		return fmt.Errorf("fightService is nil, cannot simulate fight")
	}
	p.logger.Info("Calling SimulateFight", "fight_id", fightID)

	// Simulate the fight (handles status check internally - won't re-simulate completed fights)
	startTime := time.Now()
	if err := p.fightService.SimulateFight(fightID); err != nil {
		elapsed := time.Since(startTime)
		p.logger.Error("SimulateFight failed", "fight_id", fightID, "elapsed_ms", elapsed.Milliseconds(), "error", err)
		return fmt.Errorf("failed to simulate fight %d: %w", fightID, err)
	}
	elapsed := time.Since(startTime)
	p.logger.Info("Fight simulation completed", "fight_id", fightID, "elapsed_ms", elapsed.Milliseconds())

	// MAT-184: evaluate the participants' AI career goals against the
	// finished fight. Anchored to the event's game time; a failure propagates
	// so the worker retries, and GoalService's decision-log guard makes the
	// retry a no-op.
	if p.goalSvc != nil {
		if f, ferr := p.fightService.GetByID(fightID); ferr == nil && f != nil && f.Boxer1ID != nil && f.Boxer2ID != nil {
			if err := p.goalSvc.OnFightCompleted(ctx, domain.BoxerID(*f.Boxer1ID), fightID, event.EventTime); err != nil {
				return fmt.Errorf("goal processing for boxer %d: %w", *f.Boxer1ID, err)
			}
			if err := p.goalSvc.OnFightCompleted(ctx, domain.BoxerID(*f.Boxer2ID), fightID, event.EventTime); err != nil {
				return fmt.Errorf("goal processing for boxer %d: %w", *f.Boxer2ID, err)
			}
		}
	}

	return nil
}

// getFloatField safely extracts a float64 value from a map with a default fallback.
func getFloatField(data map[string]any, key string, defaultValue float64) float64 {
	if data == nil {
		return defaultValue
	}
	val, ok := data[key]
	if !ok {
		return defaultValue
	}
	switch v := val.(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return defaultValue
	}
}

// getIntField safely extracts an int value from a map with a default fallback.
func getIntField(data map[string]any, key string, defaultValue int) int {
	if data == nil {
		return defaultValue
	}
	val, ok := data[key]
	if !ok {
		return defaultValue
	}
	switch v := val.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case int64:
		return int(v)
	default:
		return defaultValue
	}
}
