package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/news"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/retirement"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// errRetirementAlreadyApplied is an internal sentinel: the boxer is already
// retired, so this reprocessed call is a no-op. The retired_at column is the
// idempotency guard — when it is already set, SetRetiredAtTx matches zero rows
// and returns store.ErrBoxerAlreadyRetired, the effect rolls back (so no
// duplicate ai_decisions row is written), and the service reports the boxer as
// retired.
var errRetirementAlreadyApplied = errors.New("boxer already retired")

// RetirementService is the MAT-187 AI career-termination driver. On a
// scheduled-event anchor it evaluates the deterministic retirement engine and,
// when a rule fires, sets the boxer's retired_at, cancels its pending
// AI-scheduling events, and records a world event + news — all together with
// the forensic ai_decisions log row in one transaction (ADR-010). Non-AI boxers
// (no persona) are a no-op; reprocessing after retirement is a no-op
// (idempotency guard on boxers.retired_at). The boxer's already-scheduled
// fight is deliberately kept as the final bout; only the AI-scheduling chain
// (development + condition events) is cancelled.
type RetirementService struct {
	boxerStore    *store.BoxerStore
	personaStore  *store.PersonaStore
	fightStore    *store.FightStore
	goalStore     *store.GoalStore
	rankingsStore *store.RankingsStore
	eventStore    *store.ScheduledEventStore
	decisions     *DecisionService
	rules         world.ImportanceRules
	logger        logger.Logger
	worldEvents   *store.WorldEventStore // MAT-181: world event log (nil = disabled)
	newsEmitter   *news.Emitter          // MAT-192: news generation (nil = disabled)
}

// SetWorldEvents enables world-event recording for retirements (MAT-181).
func (s *RetirementService) SetWorldEvents(wes *store.WorldEventStore) {
	s.worldEvents = wes
}

// SetNewsEmitter enables news generation for retirements (MAT-192). nil (or
// never called) = disabled.
func (s *RetirementService) SetNewsEmitter(em *news.Emitter) { s.newsEmitter = em }

// NewRetirementService returns a RetirementService. rules drives the
// world-event importance for a retirement (a top-N rank is world-level, every
// other retirement is major).
func NewRetirementService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	personaStore *store.PersonaStore,
	fightStore *store.FightStore,
	goalStore *store.GoalStore,
	rankingsStore *store.RankingsStore,
	eventStore *store.ScheduledEventStore,
	rules world.ImportanceRules,
	lg logger.Logger,
) *RetirementService {
	return &RetirementService{
		boxerStore:    boxerStore,
		personaStore:  personaStore,
		fightStore:    fightStore,
		goalStore:     goalStore,
		rankingsStore: rankingsStore,
		eventStore:    eventStore,
		decisions:     NewDecisionService(db),
		rules:         rules,
		logger:        lg,
	}
}

// countConsecutiveLosses returns the number of the boxer's most recent
// consecutive completed losses, newest first. A win or a draw (no winner) ends
// the streak; unfinished fights are skipped.
func (s *RetirementService) countConsecutiveLosses(ctx context.Context, boxerID domain.BoxerID) (int, error) {
	fights, err := s.fightStore.GetByBoxer(ctx, boxerID, 100)
	if err != nil {
		return 0, err
	}
	consecutive := 0
	for _, f := range fights { // newest first (scheduled_time DESC)
		if f.Status != model.FightStatusCompleted {
			continue
		}
		if f.WinnerID == nil {
			break // a draw (no winner) ends the streak
		}
		if *f.WinnerID == int(boxerID) {
			break // a win ends the streak
		}
		consecutive++ // a completed loss
	}
	return consecutive, nil
}

// ProcessEvent evaluates the retirement decision for the boxer named by the
// anchor scheduled event at the given game time and, when a rule fires, applies
// the retirement (retired_at + cancel AI events + world event + news) with its
// decision log row in one transaction. It returns retired=true when the boxer
// is retired as a result of this call (including the idempotent no-op on an
// already-retired boxer), and false when nothing happened (non-AI boxer or no
// rule fired).
func (s *RetirementService) ProcessEvent(ctx context.Context, event *model.ScheduledEvent) (bool, error) {
	// The decision time is anchored to the event's game time (deterministic,
	// not wall clock): the seed and the age/stage evaluation all derive from it.
	now := event.EventTime
	boxerID := domain.BoxerID(event.BoxerID)

	// Non-AI boxers (no persona) never retire.
	if _, err := s.personaStore.GetByBoxerID(ctx, int(boxerID)); errors.Is(err, store.ErrPersonaNotFound) {
		s.logger.Info("Retirement evaluation for non-AI boxer, skipping", "boxer_id", int(boxerID))
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("fetch persona for boxer %d: %w", boxerID, err)
	}

	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		return false, fmt.Errorf("fetch boxer %d: %w", boxerID, err)
	}

	// Idempotency: an already-retired boxer is a no-op. The authoritative guard
	// is boxers.retired_at inside the transaction (SetRetiredAtTx); this early
	// return just avoids re-evaluating and re-logging.
	if boxer.RetiredAt != nil {
		s.logger.Info("Boxer already retired, skipping", "boxer_id", int(boxerID))
		return true, nil
	}

	persona, err := s.personaStore.GetByBoxerID(ctx, int(boxerID))
	if err != nil {
		return false, fmt.Errorf("fetch persona for boxer %d: %w", boxerID, err)
	}

	// Age is game-time adjusted only when the boxer carries an age_as_of anchor
	// (a freshly created boxer has a NULL anchor and its recorded age stands).
	age := boxer.Age
	if boxer.AgeAsOf != nil {
		age = domain.AgeAt(boxer.Age, *boxer.AgeAsOf, now)
	}
	totalFights := boxer.Wins + boxer.Losses + boxer.Draws
	stage := domain.ClassifyStage(age, boxer.Level, totalFights)

	consecutive, err := s.countConsecutiveLosses(ctx, boxerID)
	if err != nil {
		return false, fmt.Errorf("count consecutive losses for boxer %d: %w", boxerID, err)
	}

	hasGoal := false
	if has, gerr := s.goalStore.HasAchievedGoalOfType(ctx, int(boxerID), "retirement"); gerr == nil {
		hasGoal = has
	} else {
		s.logger.Warn("Failed to check retirement goal", "boxer_id", int(boxerID), "error", gerr.Error())
	}

	in := retirement.Input{
		Age:               age,
		Stage:             stage,
		Discipline:        persona.Discipline,
		Ambition:          persona.Ambition,
		Health:            boxer.Health,
		FatigueScore:      boxer.FatigueScore,
		ConsecutiveLosses: consecutive,
		HasRetirementGoal: hasGoal,
	}
	outcome := retirement.Evaluate(in)

	if !outcome.Retire {
		s.logger.Debug("No retirement rule fired",
			"boxer_id", int(boxerID),
			"age", age,
			"stage", string(stage),
			"consecutive_losses", consecutive,
			"has_retirement_goal", hasGoal)
		return false, nil
	}

	rank := 0
	if pos, rerr := s.rankingsStore.GetRankingByPosition(ctx, int(boxerID), model.RankingByPowerScore); rerr == nil && pos != nil {
		rank = pos.Rank
	}

	seed := ai.SeedAt(boxerID, domain.FromTime(now))
	rec := ai.DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     domain.FromTime(now),
		Subsystem:     ai.SubsystemRetirement,
		EngineVersion: retirement.Version,
		Seed:          seed,
		Action:        "retire",
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"rule":                outcome.Rule,
			"age":                 age,
			"stage":               string(stage),
			"consecutive_losses":  consecutive,
			"has_retirement_goal": hasGoal,
			"rank":                rank,
			"anchor_event_id":     event.ID,
		},
	}

	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		// The retired_at guard is the idempotency check: if it is already set,
		// this update matches zero rows and we bail before writing anything
		// else, so the transaction rolls back with no duplicate log row.
		if err := s.boxerStore.SetRetiredAtTx(ctx, tx, int(boxerID), now); err != nil {
			if errors.Is(err, store.ErrBoxerAlreadyRetired) {
				return errRetirementAlreadyApplied
			}
			return err
		}

		// Cancel the boxer's pending AI-scheduling chain (keep the anchor event
		// and any non-AI event, and never the already-booked fight).
		if s.eventStore != nil {
			if err := s.eventStore.CancelAIPendingTx(ctx, tx, int(boxerID), event.ID); err != nil {
				return err
			}
		}

		// MAT-181: one world event for the retirement (importance from rank).
		if s.worldEvents != nil {
			importance := world.Classify(s.rules, world.EventRetirement, world.RankInput{PreRank: rank})
			ev := world.Event{
				Type:       world.EventRetirement,
				Importance: importance,
				ActorID:    int(boxerID),
				Data: map[string]any{
					"rule": outcome.Rule,
					"age":  age,
					"rank": rank,
				},
				OccurredAt: now,
			}
			id, werr := s.worldEvents.InsertTx(ctx, tx, ev)
			if werr != nil {
				return werr
			}
			if s.newsEmitter != nil {
				if err := s.newsEmitter.EmitTx(ctx, tx, id, ev); err != nil {
					return err
				}
			}
		}
		return nil
	})

	if errors.Is(recordErr, errRetirementAlreadyApplied) {
		s.logger.Info("Retirement already recorded, skipping", "boxer_id", int(boxerID))
		return true, nil
	}
	if recordErr != nil {
		return false, fmt.Errorf("apply retirement for boxer %d: %w", boxerID, recordErr)
	}

	s.logger.Info("Retirement applied",
		"boxer_id", int(boxerID),
		"rule", outcome.Rule,
		"age", age,
		"rank", rank)
	return true, nil
}
