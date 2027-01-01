package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/fight"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// actionSimulateFight is the decision-log action for an executed fight (MAT-194).
const actionSimulateFight = "simulate_fight"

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
	recoveryService *RecoveryService  // MAT-154: For health restoration during recovery events
	fightStore      *store.FightStore // MAT-194: fight cancellation on simulation failure
	decisions       *DecisionService  // MAT-179/194: forensic decision log for executed fights
	logger          logger.Logger

	developmentSvc *DevelopmentService // MAT-183: periodic AI boxer growth/decline
	goalSvc        *GoalService        // MAT-184: post-fight AI career-goal evaluation
	conditionSvc   *ConditionService   // MAT-186: autonomous AI train/rest/idle decisions
	retirementSvc  *RetirementService  // MAT-187: AI career termination (age/streak/goal/burnout)
	setbackSvc     *SetbackService     // MAT-198: post-fight setback reactions + comeback gate
	milestoneSvc   *MilestoneService   // MAT-199: post-fight career milestone detection
	rivalrySvc     *RivalryService     // MAT-205: pair-level rivalry formation/escalation/decay
}

// SetFightStore injects the fight store used to cancel fights whose simulation
// failed (MAT-194). Optional: without it, a failed simulation leaves the fight
// in its current state and only the event is marked failed.
func (p *EventProcessor) SetFightStore(s *store.FightStore) {
	p.fightStore = s
}

// SetDecisionService injects the MAT-179 decision service used to log executed
// AI fights (MAT-194). Optional: without it, no fight-execution decisions are
// recorded.
func (p *EventProcessor) SetDecisionService(s *DecisionService) {
	p.decisions = s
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

// SetSetbackService injects the MAT-198 setback service (optional: when a
// worker has not wired it in, no AI boxer ever reacts to setbacks or comes back).
func (p *EventProcessor) SetSetbackService(s *SetbackService) {
	p.setbackSvc = s
}

// SetMilestoneService injects the MAT-199 milestone service (optional: when a
// worker has not wired it in, no career milestones are ever detected).
func (p *EventProcessor) SetMilestoneService(s *MilestoneService) {
	p.milestoneSvc = s
}

// SetRivalryService injects the MAT-205 rivalry service (optional: when a
// worker has not wired it in, no rivalries ever form).
func (p *EventProcessor) SetRivalryService(s *RivalryService) {
	p.rivalrySvc = s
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

// processCompetition handles competition events (MAT-194). It is the single
// carrier of AI fight execution: a due event referencing a scheduled AI fight
// runs the fight through the deterministic engine and applies post-fight
// effects. failure handling: a failed simulation explicitly cancels the fight
// so it is never left stuck in 'scheduled' past its time without a reason.
func (p *EventProcessor) processCompetition(ctx context.Context, event *model.ScheduledEvent) error {
	return p.executeFight(ctx, event)
}

// processFightSimulate handles legacy fight simulation events (player-booked
// fights, MAT-99). It routes through the same execution core as competition
// events so the worker stays single-path; only the event type differs.
func (p *EventProcessor) processFightSimulate(ctx context.Context, event *model.ScheduledEvent) error {
	return p.executeFight(ctx, event)
}

// executeFight is the shared fight-execution core (MAT-194): extract the
// fight_id, simulate through FightService, record the forensic decision, and
// evaluate post-fight goals. On simulation failure the fight is explicitly
// cancelled (when a fight store is wired) so no fight lingers in 'scheduled'
// past its time; the error propagates either way so the event marks failed.
func (p *EventProcessor) executeFight(ctx context.Context, event *model.ScheduledEvent) error {
	p.logger.Info("Starting fight execution", "event_id", event.ID, "boxer_id", event.BoxerID, "event_type", event.EventType)

	// Unmarshal fight event data
	var data map[string]any
	if len(event.EventData) > 0 {
		if err := json.Unmarshal(event.EventData, &data); err != nil {
			p.logger.Error("JSON unmarshal failed", "event_id", event.ID, "error", err)
			return fmt.Errorf("%w: failed to unmarshal fight event data: %w", ErrInvalidEventData, err)
		}
	} else {
		p.logger.Warn("Event has empty EventData", "event_id", event.ID)
		data = map[string]any{}
	}

	// Extract fight_id from data
	fightID := getIntField(data, "fight_id", 0)
	if fightID <= 0 {
		return fmt.Errorf("%w: invalid fight_id in event data (got %d)", ErrFightNotFound, fightID)
	}

	// Check if fight service is initialized
	if p.fightService == nil {
		p.logger.Error("fightService is nil")
		return fmt.Errorf("fightService is nil, cannot simulate fight")
	}

	// Simulate the fight (handles status check internally - won't re-simulate
	// completed fights; idempotent per fight).
	startTime := time.Now()
	simErr := p.fightService.SimulateFight(fightID)
	if simErr != nil {
		elapsed := time.Since(startTime)
		p.logger.Error("SimulateFight failed", "fight_id", fightID, "elapsed_ms", elapsed.Milliseconds(), "error", simErr)
		// MAT-194: never leave a fight stuck in 'scheduled' past its time —
		// cancel it explicitly with the failure reason. The cancellation is
		// best-effort (the fight may already be gone or completed); any error
		// here is logged, not propagated, so the original failure surfaces.
		p.cancelFailedFight(ctx, fightID, simErr)
		return fmt.Errorf("failed to simulate fight %d: %w", fightID, simErr)
	}
	elapsed := time.Since(startTime)
	p.logger.Info("Fight simulation completed", "fight_id", fightID, "elapsed_ms", elapsed.Milliseconds())

	// MAT-179/194: record the forensic decision row for an executed fight —
	// seed and engine version exactly as the engine used them. Best-effort: a
	// logging failure is warn-logged, never fails the event (the fight row
	// itself carries simulation_version, so nothing forensic is lost).
	p.recordFightDecision(ctx, event, fightID)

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

	// MAT-199: detect career milestones for both participants after goal
	// evaluation (order matters per spec: records → goals → milestones →
	// setbacks). Anchored to the event's game time; a failure propagates so the
	// worker retries, and the decision-log guard makes the retry a no-op.
	if p.milestoneSvc != nil {
		if f, ferr := p.fightService.GetByID(fightID); ferr == nil && f != nil && f.Boxer1ID != nil && f.Boxer2ID != nil {
			if err := p.milestoneSvc.OnFightCompleted(ctx, domain.BoxerID(*f.Boxer1ID), fightID, event.EventTime); err != nil {
				return fmt.Errorf("milestone processing for boxer %d: %w", *f.Boxer1ID, err)
			}
			if err := p.milestoneSvc.OnFightCompleted(ctx, domain.BoxerID(*f.Boxer2ID), fightID, event.EventTime); err != nil {
				return fmt.Errorf("milestone processing for boxer %d: %w", *f.Boxer2ID, err)
			}
		}
	}

	// MAT-198: run the setback pipeline for both participants after goal
	// evaluation (order matters: setback-revised goals are evaluated by the
	// goal service at the NEXT completed fight, not this one). Anchored to the
	// event's game time; a failure propagates so the worker retries, and the
	// decision-log guard makes the retry a no-op.
	if p.setbackSvc != nil {
		if f, ferr := p.fightService.GetByID(fightID); ferr == nil && f != nil && f.Boxer1ID != nil && f.Boxer2ID != nil {
			if err := p.setbackSvc.OnFightCompleted(ctx, domain.BoxerID(*f.Boxer1ID), fightID, event.EventTime); err != nil {
				return fmt.Errorf("setback processing for boxer %d: %w", *f.Boxer1ID, err)
			}
			if err := p.setbackSvc.OnFightCompleted(ctx, domain.BoxerID(*f.Boxer2ID), fightID, event.EventTime); err != nil {
				return fmt.Errorf("setback processing for boxer %d: %w", *f.Boxer2ID, err)
			}
		}
	}

	// MAT-205: evaluate the pair's rivalry rules after the per-boxer pipelines
	// (records → goals → milestones → setbacks → rivalries). Pair-level: called
	// ONCE per fight. Anchored to the event's game time; a failure propagates
	// so the worker retries, and the decision-log guard makes the retry a no-op.
	if p.rivalrySvc != nil {
		if err := p.rivalrySvc.OnFightCompleted(ctx, fightID, event.EventTime); err != nil {
			return fmt.Errorf("rivalry processing for fight %d: %w", fightID, err)
		}
	}

	return nil
}

// cancelFailedFight cancels a fight whose simulation failed (MAT-194). It is
// best-effort: ErrFightNotFound / ErrFightCannotCancel are expected when the
// fight already moved on, and any other error is logged without masking the
// original simulation failure.
func (p *EventProcessor) cancelFailedFight(ctx context.Context, fightID int, cause error) {
	if p.fightStore == nil {
		p.logger.Warn("Fight store not wired; failed fight left in current state", "fight_id", fightID)
		return
	}
	reason := fmt.Sprintf("simulation_failed: %v", cause)
	if err := p.fightStore.CancelFight(ctx, domain.FightID(fightID), reason); err != nil {
		if errors.Is(err, store.ErrFightNotFound) || errors.Is(err, store.ErrFightCannotCancel) {
			p.logger.Info("Failed fight already resolved; no cancellation needed", "fight_id", fightID, "status_err", err.Error())
			return
		}
		p.logger.Error("Failed to cancel fight after simulation failure", "fight_id", fightID, "error", err)
	} else {
		p.logger.Info("Cancelled fight after simulation failure", "fight_id", fightID, "reason", reason)
	}
}

// recordFightDecision logs one forensic decision row for an executed fight
// (MAT-179 contract, MAT-194): the engine's actual seed and version, so the
// result is reproducible from inputs + seed. Best-effort — errors are logged.
func (p *EventProcessor) recordFightDecision(ctx context.Context, event *model.ScheduledEvent, fightID int) {
	if p.decisions == nil || p.fightService == nil {
		return
	}
	f, err := p.fightService.GetByID(fightID)
	if err != nil || f == nil || f.Boxer1ID == nil || f.Boxer2ID == nil {
		p.logger.Warn("Fight execution decision not logged: fight unreadable", "fight_id", fightID)
		return
	}

	seed := int64(fightID*1000 + *f.Boxer1ID + *f.Boxer2ID) // engine seed formula (MAT-114)
	engineVersion := f.SimulationVersion
	if engineVersion == "" {
		engineVersion = "unknown"
	}

	rec := ai.DecisionRecord{
		BoxerID:       domain.BoxerID(*f.Boxer1ID),
		DecidedAt:     domain.FromTime(event.EventTime),
		Subsystem:     ai.SubsystemFightExecution,
		EngineVersion: engineVersion,
		Seed:          seed,
		Action:        actionSimulateFight,
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"fight_id":           fightID,
			"boxer1_id":          *f.Boxer1ID,
			"boxer2_id":          *f.Boxer2ID,
			"event_id":           event.ID,
			"event_type":         string(event.EventType),
			"simulation_version": engineVersion,
		},
	}
	if err := p.decisions.RecordDecision(ctx, rec); err != nil {
		p.logger.Warn("Fight execution decision not logged", "fight_id", fightID, "error", err.Error())
	}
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
