package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/condition"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// filterTrainableTypeIDs returns the IDs of training types that would grow at
// least one of the boxer's current stats. A type whose every targeted stat is
// already at the 100 cap yields no gain, so it is dropped — the AI trains what
// is left and Idles when nothing is left (R5 balance).
func filterTrainableTypeIDs(types []*model.TrainingType, str, def, agi float64) []int {
	ids := make([]int, 0, len(types))
	for _, tt := range types {
		eff := tt.StrengthGainFactor*statGainMultiplier(str) +
			tt.DefenseGainFactor*statGainMultiplier(def) +
			tt.AgilityGainFactor*statGainMultiplier(agi)
		if eff > 1e-9 {
			ids = append(ids, tt.ID)
		}
	}
	return ids
}

// affordableTrainHours caps a planned training duration to what the boxer can
// pay in energy, and reports whether the result is long enough to be worth
// scheduling. ok=false means the boxer cannot afford even a minimum one-hour
// session, so the tick should Idle instead (R5 affordability gate).
func affordableTrainHours(energy float64, costPerHour int, planHours float64) (float64, bool) {
	if costPerHour <= 0 {
		return planHours, true
	}
	hours := planHours
	if cap := energy / float64(costPerHour); hours > cap {
		hours = cap
	}
	return hours, hours >= 1.0
}

// errConditionSkipped is returned when a condition decision for this event was
// already recorded (crash-recovery reprocessing) so the caller logs + no-ops
// without re-applying the effect or re-chaining.
var errConditionSkipped = errors.New("condition decision already recorded")

// ConditionService is the AI condition manager (MAT-186): on each scheduled
// 'condition' tick it evaluates a pure, seeded plan (train / rest / idle) for an
// AI boxer, applies exactly one effect, and chains the next tick — atomically
// and idempotently, with a decision-log entry. It mirrors DevelopmentService's
// structure but drives condition (fatigue/energy) management rather than growth.
type ConditionService struct {
	boxerStore           *store.BoxerStore
	personaStore         *store.PersonaStore
	eventStore           *store.ScheduledEventStore
	trainingSessionStore *store.TrainingSessionStore
	trainingTypeStore    *store.TrainingTypeStore
	fightStore           *store.FightStore
	goalStore            *store.GoalStore
	recoveryService      *RecoveryService
	decisions            *DecisionService

	interval         time.Duration
	maxTrainHours    float64
	minRestHours     int
	maxRestHours     int
	trainEnergyFloor float64
	fightLeadHours   float64
	logger           logger.Logger
}

// NewConditionService wires a ConditionService. interval/maxTrainHours/minRest/
// maxRest/trainEnergyFloor/fightLeadHours bound the pure engine (condition.Input);
// they come from config (Task 6).
func NewConditionService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	personaStore *store.PersonaStore,
	eventStore *store.ScheduledEventStore,
	trainingSessionStore *store.TrainingSessionStore,
	trainingTypeStore *store.TrainingTypeStore,
	fightStore *store.FightStore,
	goalStore *store.GoalStore,
	recoveryService *RecoveryService,
	interval time.Duration,
	maxTrainHours float64,
	minRestHours, maxRestHours int,
	trainEnergyFloor, fightLeadHours float64,
	lg logger.Logger,
) *ConditionService {
	return &ConditionService{
		boxerStore:           boxerStore,
		personaStore:         personaStore,
		eventStore:           eventStore,
		trainingSessionStore: trainingSessionStore,
		trainingTypeStore:    trainingTypeStore,
		fightStore:           fightStore,
		goalStore:            goalStore,
		recoveryService:      recoveryService,
		decisions:            NewDecisionService(db),
		interval:             interval,
		maxTrainHours:        maxTrainHours,
		minRestHours:         minRestHours,
		maxRestHours:         maxRestHours,
		trainEnergyFloor:     trainEnergyFloor,
		fightLeadHours:       fightLeadHours,
		logger:               lg,
	}
}

// EnsureEvents top-ups/chain a 'condition' event for each AI boxer that is not
// already pending, at `now` + interval. Idempotent. Delegates to the store.
func (s *ConditionService) EnsureEvents(ctx context.Context, now time.Time) (int64, error) {
	return s.eventStore.EnsureConditionEvents(ctx, now, s.interval)
}

// ProcessEvent evaluates and applies one condition decision for an AI boxer's
// scheduled event. Player boxers (no persona) are skipped. The decision, its
// single effect, and the next-tick chain commit atomically; reprocessing the
// same event row is a no-op.
func (s *ConditionService) ProcessEvent(ctx context.Context, event *model.ScheduledEvent) error {
	boxerID := domain.BoxerID(event.BoxerID)
	at := event.EventTime

	// (1) no persona ⇒ not an AI boxer ⇒ skip entirely (no log row, no effect).
	persona, err := s.personaStore.GetByBoxerID(ctx, event.BoxerID)
	if err != nil {
		if errors.Is(err, store.ErrPersonaNotFound) {
			s.logger.Info("condition: boxer has no persona (not AI); skipping", "boxer_id", event.BoxerID)
			return nil
		}
		return fmt.Errorf("condition: fetch persona %d: %w", event.BoxerID, err)
	}

	// (2) load the boxer and build the pure engine's inputs.
	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		return fmt.Errorf("condition: fetch boxer %d: %w", event.BoxerID, err)
	}

	types, err := s.trainingTypeStore.GetAll(ctx)
	if err != nil {
		return fmt.Errorf("condition: fetch training types: %w", err)
	}
	typeIDs := filterTrainableTypeIDs(types, boxer.Strength, boxer.Defense, boxer.Agility)

	goals, err := s.goalStore.GetActive(ctx, event.BoxerID)
	if err != nil {
		return fmt.Errorf("condition: fetch goals %d: %w", event.BoxerID, err)
	}

	in := condition.Input{
		Discipline:          persona.Discipline,
		Caution:             persona.Caution,
		Ambition:            persona.Ambition,
		Aggression:          persona.Aggression,
		Health:              boxer.Health,
		Energy:              boxer.Energy,
		Fatigue:             boxer.FatigueScore,
		OnForcedRest:        boxer.ForcedRestUntil != nil && at.Before(*boxer.ForcedRestUntil),
		OnForcedRecovery:    boxer.ForcedRecoveryUntil != nil && at.Before(*boxer.ForcedRecoveryUntil),
		UpcomingFightHours:  s.upcomingFightHours(ctx, boxerID, at),
		GoalsRewardTraining: len(goals) > 0,
		TrainingTypes:       typeIDs,
		MaxTrainHours:       s.maxTrainHours,
		MinRestHours:        s.minRestHours,
		MaxRestHours:        s.maxRestHours,
		TrainEnergyFloor:    s.trainEnergyFloor,
		FightLeadHours:      s.fightLeadHours,
		Seed:                ai.SeedAt(boxerID, domain.FromTime(at)),
	}

	// (3) anti-dup gate: an already-pending session or rest event forces Idle so
	// a second training/rest is never scheduled on top of the first.
	pendingSessions, err := s.trainingSessionStore.GetPendingByBoxerID(ctx, boxerID)
	if err != nil {
		return fmt.Errorf("condition: fetch pending sessions %d: %w", event.BoxerID, err)
	}
	pendingRest, err := s.eventStore.GetPendingByBoxerIDAndType(ctx, boxerID, model.EventTypeRest)
	if err != nil {
		return fmt.Errorf("condition: fetch pending rest %d: %w", event.BoxerID, err)
	}

	plan := condition.Evaluate(in)
	if len(pendingSessions) > 0 || len(pendingRest) > 0 {
		plan = condition.Plan{Action: condition.ActionIdle}
	}

	// Affordability: a session must never cost more energy than the boxer has, or
	// it could never complete (R5). Cap the planned hours to what the boxer can
	// pay; drop the plan to Idle if that leaves under an hour of training.
	var trainType *model.TrainingType
	if plan.Action == condition.ActionTrain {
		tt, terr := s.trainingTypeStore.GetByID(ctx, domain.TrainingTypeID(plan.TrainingTypeID))
		if terr != nil {
			return fmt.Errorf("condition: fetch training type %d: %w", plan.TrainingTypeID, terr)
		}
		trainType = tt
		hours, ok := affordableTrainHours(boxer.Energy, tt.EnergyCost, plan.TrainHours)
		if !ok {
			plan = condition.Plan{Action: condition.ActionIdle}
		} else {
			plan.TrainHours = hours
		}
	}

	// (4) the decision log entry (pure inputs + the chosen plan). event_id is the
	// idempotency anchor matched by RecordedForTx on reprocessing.
	rec := ai.DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     domain.FromTime(at),
		Subsystem:     ai.SubsystemCondition,
		EngineVersion: condition.Version,
		Seed:          in.Seed,
		Action:        actionName(plan.Action),
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"event_id":              event.ID,
			"discipline":            persona.Discipline,
			"caution":               persona.Caution,
			"ambition":              persona.Ambition,
			"aggression":            persona.Aggression,
			"health":                boxer.Health,
			"energy":                boxer.Energy,
			"fatigue":               boxer.FatigueScore,
			"forced_rest":           in.OnForcedRest,
			"forced_recovery":       in.OnForcedRecovery,
			"upcoming_fight_hours":  in.UpcomingFightHours,
			"goals_reward_training": in.GoalsRewardTraining,
			"plan": map[string]any{
				"action":           actionName(plan.Action),
				"training_type_id": plan.TrainingTypeID,
				"train_hours":      plan.TrainHours,
				"rest_hours":       plan.RestHours,
			},
		},
	}

	// (5) apply exactly one effect + chain the next tick, atomically with the log.
	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		recorded, gerr := s.decisions.RecordedForTx(ctx, tx, string(ai.SubsystemCondition), event.BoxerID, "event_id", strconv.Itoa(event.ID))
		if gerr != nil {
			return gerr
		}
		if recorded {
			return errConditionSkipped
		}
		switch plan.Action {
		case condition.ActionTrain:
			completion := at.Add(time.Duration(plan.TrainHours * float64(time.Hour)))
			session := &model.TrainingSession{
				BoxerID:                 event.BoxerID,
				TrainingTypeID:          plan.TrainingTypeID,
				DurationHours:           plan.TrainHours,
				PlannedStrengthGain:     trainType.StrengthGainFactor * plan.TrainHours,
				PlannedDefenseGain:      trainType.DefenseGainFactor * plan.TrainHours,
				PlannedAgilityGain:      trainType.AgilityGainFactor * plan.TrainHours,
				ScheduledCompletionTime: &completion,
				Status:                  model.TrainingSessionPending,
			}
			if err := s.trainingSessionStore.CreateTx(ctx, tx, session); err != nil {
				return fmt.Errorf("condition: create training session: %w", err)
			}
		case condition.ActionRest:
			if err := s.recoveryService.ScheduleRestTx(ctx, tx, boxerID, plan.RestHours, at.Add(time.Duration(plan.RestHours)*time.Hour), nil); err != nil {
				return fmt.Errorf("condition: schedule rest: %w", err)
			}
		case condition.ActionIdle:
			// no effect; the chain below keeps the cycle alive.
		}
		return s.eventStore.ScheduleConditionNextTx(ctx, tx, event.BoxerID, at.Add(s.interval))
	})
	if recordErr != nil {
		if errors.Is(recordErr, errConditionSkipped) {
			s.logger.Info("condition: decision already recorded; skipping", "boxer_id", event.BoxerID, "event_id", event.ID)
			return nil
		}
		return fmt.Errorf("condition: %w", recordErr)
	}

	s.logger.Debug("condition: decision made", "boxer_id", event.BoxerID, "action", actionName(plan.Action), "event_id", event.ID)
	return nil
}

// upcomingFightHours returns the hours from `now` until the boxer's soonest
// future scheduled/in-progress fight, or -1 if none.
func (s *ConditionService) upcomingFightHours(ctx context.Context, boxerID domain.BoxerID, now time.Time) float64 {
	fights, err := s.fightStore.GetByBoxer(ctx, boxerID, 50)
	if err != nil {
		s.logger.Debug("condition: fetch fights failed", "boxer_id", boxerID, "error", err)
		return -1
	}
	best := -1.0
	for _, f := range fights {
		if f.ScheduledTime == nil {
			continue
		}
		if f.Boxer1ID != int(boxerID) && f.Boxer2ID != int(boxerID) {
			continue
		}
		if f.Status != model.FightStatusScheduled && f.Status != model.FightStatusInProgress {
			continue
		}
		dt := f.ScheduledTime.Sub(now)
		if dt < 0 {
			continue
		}
		hours := dt.Hours()
		if best < 0 || hours < best {
			best = hours
		}
	}
	return best
}

// actionName maps a condition.Action to its decision-log string.
func actionName(a condition.Action) string {
	switch a {
	case condition.ActionTrain:
		return "train"
	case condition.ActionRest:
		return "rest"
	default:
		return "idle"
	}
}
