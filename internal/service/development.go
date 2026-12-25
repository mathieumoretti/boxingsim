package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/development"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// errDevelopmentSkipped is an internal sentinel: the effect for this event
// was already applied (log row exists), so the reprocessed event is a no-op.
var errDevelopmentSkipped = errors.New("development evaluation already recorded")

// DevelopmentService drives the MAT-183 living population: each period it
// evaluates one AI boxer's growth/decline with the deterministic
// development engine, applies the result, chains the next evaluation, and
// appends the forensic decision log row — all in one transaction.
type DevelopmentService struct {
	boxerStore    *store.BoxerStore
	trainingStore *store.TrainingSessionStore
	personaStore  *store.PersonaStore
	eventStore    *store.ScheduledEventStore
	decisions     *DecisionService
	period        time.Duration
	maxDelta      float64
	logger        logger.Logger
}

// NewDevelopmentService returns a DevelopmentService. period is the game-time
// evaluation period (development.period_days from config); maxDelta bounds
// each per-stat swing per evaluation (development.max_delta).
func NewDevelopmentService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	trainingStore *store.TrainingSessionStore,
	personaStore *store.PersonaStore,
	eventStore *store.ScheduledEventStore,
	period time.Duration,
	maxDelta float64,
	lg logger.Logger,
) *DevelopmentService {
	return &DevelopmentService{
		boxerStore:    boxerStore,
		trainingStore: trainingStore,
		personaStore:  personaStore,
		eventStore:    eventStore,
		decisions:     NewDecisionService(db),
		period:        period,
		maxDelta:      maxDelta,
		logger:        lg,
	}
}

// EnsureEvents is the idempotent top-up: every AI boxer without a pending or
// processing development event gets one scheduled. Returns events created.
func (s *DevelopmentService) EnsureEvents(ctx context.Context, now time.Time) (int64, error) {
	return s.eventStore.EnsureDevelopmentEvents(ctx, now, s.period)
}

// ProcessEvent applies one development evaluation for the event's boxer.
// Non-AI boxers (no persona) are a no-op. Reprocessing an already-applied
// event (crash recovery) is detected via the decision log and skipped.
func (s *DevelopmentService) ProcessEvent(ctx context.Context, event *model.ScheduledEvent) error {
	boxerID := domain.BoxerID(event.BoxerID)

	persona, err := s.personaStore.GetByBoxerID(ctx, event.BoxerID)
	if errors.Is(err, store.ErrPersonaNotFound) {
		s.logger.Info("Development event for non-AI boxer, skipping",
			"event_id", event.ID, "boxer_id", event.BoxerID)
		return nil
	}
	if err != nil {
		return fmt.Errorf("failed to fetch persona for boxer %d: %w", event.BoxerID, err)
	}

	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		return fmt.Errorf("failed to fetch boxer %d: %w", event.BoxerID, err)
	}

	// MAT-187 defensive skip: a boxer that retired (retired_at set) must not
	// gain development, even if a development event reaches this path (e.g. it
	// was already in flight when retirement was applied on another anchor).
	if boxer.RetiredAt != nil {
		s.logger.Info("Development event for retired boxer, skipping",
			"event_id", event.ID, "boxer_id", event.BoxerID)
		return nil
	}

	at := event.EventTime
	var ageAsOf time.Time
	if boxer.AgeAsOf != nil {
		ageAsOf = *boxer.AgeAsOf
	}
	age := domain.AgeAt(boxer.Age, ageAsOf, at)
	totalFights := boxer.Wins + boxer.Losses + boxer.Draws
	stage := domain.ClassifyStage(age, boxer.Level, totalFights)

	winRate := 0.5
	if totalFights > 0 {
		winRate = float64(boxer.Wins) / float64(totalFights)
	}

	trainingCount, err := s.trainingStore.CountCompletedBetween(ctx, boxerID, at.Add(-s.period), at)
	if err != nil {
		return fmt.Errorf("failed to count completed training for boxer %d: %w", event.BoxerID, err)
	}

	seed := ai.SeedAt(boxerID, domain.FromTime(at))
	in := development.Input{
		Age:           age,
		Stage:         stage,
		Potential:     persona.Potential,
		Discipline:    persona.Discipline,
		Ambition:      persona.Ambition,
		WinRate:       winRate,
		TrainingCount: trainingCount,
		MaxDelta:      s.maxDelta,
		Seed:          seed,
	}
	deltas := development.Evaluate(in)
	newStrength := development.ClampStat(boxer.Strength, deltas.Strength)
	newDefense := development.ClampStat(boxer.Defense, deltas.Defense)
	newAgility := development.ClampStat(boxer.Agility, deltas.Agility)

	rec := ai.DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     domain.FromTime(at),
		Subsystem:     ai.SubsystemDevelopment,
		EngineVersion: development.Version,
		Seed:          seed,
		Action:        "evaluate",
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"event_id":       event.ID,
			"age":            age,
			"stage":          stage.String(),
			"potential":      persona.Potential,
			"discipline":     persona.Discipline,
			"ambition":       persona.Ambition,
			"win_rate":       winRate,
			"training_count": trainingCount,
			"max_delta":      s.maxDelta,
		},
	}

	nextEventTime := at.Add(s.period)
	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		recorded, gerr := s.decisions.AlreadyRecordedTx(ctx, tx, event.ID)
		if gerr != nil {
			return gerr
		}
		if recorded {
			return errDevelopmentSkipped
		}
		if serr := s.boxerStore.SetStatsTx(ctx, tx, boxerID, newStrength, newDefense, newAgility); serr != nil {
			return serr
		}
		return s.eventStore.ScheduleDevelopmentNextTx(ctx, tx, event.BoxerID, nextEventTime)
	})

	if errors.Is(recordErr, errDevelopmentSkipped) {
		s.logger.Info("Development evaluation already recorded, skipping",
			"event_id", event.ID, "boxer_id", event.BoxerID)
		return nil
	}
	if recordErr != nil {
		return fmt.Errorf("failed to record development for boxer %d: %w", event.BoxerID, recordErr)
	}

	s.logger.Info("Development evaluation applied",
		"event_id", event.ID,
		"boxer_id", event.BoxerID,
		"age", age,
		"stage", stage.String(),
		"strength", newStrength,
		"defense", newDefense,
		"agility", newAgility,
		"next_event_time", nextEventTime)
	return nil
}
