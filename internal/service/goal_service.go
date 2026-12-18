package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/goals"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/news"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// errGoalsSkipped is an internal sentinel: the decision for this anchor is
// already recorded (log row exists), so the reprocessed call is a no-op.
var errGoalsSkipped = errors.New("goal decision already recorded")

// GoalService drives the MAT-184 AI career-goal lifecycle: initial selection
// for seeded AI boxers, goal evaluation on each completed fight, and
// re-selection when a boxer's active set drops below minActive. Every
// mutation is applied together with its forensic ai_decisions log row in one
// transaction (ADR-010), and reprocessing the same anchor is a no-op.
type GoalService struct {
	boxerStore    *store.BoxerStore
	personaStore  *store.PersonaStore
	fightStore    *store.FightStore
	rankingsStore *store.RankingsStore
	goalStore     *store.GoalStore
	decisions     *DecisionService
	maxAge        time.Duration
	minActive     int
	maxActive     int
	logger        logger.Logger
	worldEvents   *store.WorldEventStore // MAT-181: world event log (nil = recording disabled)
	newsEmitter   *news.Emitter          // MAT-192: news generation (nil = disabled)
}

// SetWorldEvents enables world-event recording for goal achievements (MAT-181).
func (s *GoalService) SetWorldEvents(wes *store.WorldEventStore) {
	s.worldEvents = wes
}

// SetNewsEmitter enables news generation for goal achievements (MAT-192).
// nil (or never called) = disabled.
func (s *GoalService) SetNewsEmitter(em *news.Emitter) { s.newsEmitter = em }

// NewGoalService returns a GoalService. maxAge bounds goal freshness;
// minActive/maxActive bound the boxer's active goal set.
func NewGoalService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	personaStore *store.PersonaStore,
	fightStore *store.FightStore,
	rankingsStore *store.RankingsStore,
	goalStore *store.GoalStore,
	maxAge time.Duration,
	minActive, maxActive int,
	lg logger.Logger,
) *GoalService {
	return &GoalService{
		boxerStore:    boxerStore,
		personaStore:  personaStore,
		fightStore:    fightStore,
		rankingsStore: rankingsStore,
		goalStore:     goalStore,
		decisions:     NewDecisionService(db),
		maxAge:        maxAge,
		minActive:     minActive,
		maxActive:     maxActive,
		logger:        lg,
	}
}

// buildSnapshot assembles the pure, serializable input to the goals engine:
// persona drives, career record, measured stats, current rank, win streak,
// and the rival pool. Any sub-source that is unavailable degrades to its
// neutral value (rank 0, empty pool) rather than failing the decision.
func (s *GoalService) buildSnapshot(ctx context.Context, boxerID domain.BoxerID, now time.Time, defeated *int) (goals.Snapshot, error) {
	persona, err := s.personaStore.GetByBoxerID(ctx, int(boxerID))
	if err != nil {
		return goals.Snapshot{}, err
	}

	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		return goals.Snapshot{}, fmt.Errorf("fetch boxer %d: %w", boxerID, err)
	}

	rank := 0
	if pos, rerr := s.rankingsStore.GetRankingByPosition(ctx, int(boxerID), model.RankingByPowerScore); rerr == nil && pos != nil {
		rank = pos.Rank
	}

	consecutive := 0
	if fights, ferr := s.fightStore.GetByBoxer(ctx, boxerID, 100); ferr == nil {
		for _, f := range fights { // newest first (scheduled_time DESC)
			if f.Status != model.FightStatusCompleted {
				continue
			}
			if f.WinnerID != nil && *f.WinnerID == int(boxerID) {
				consecutive++
			} else {
				break
			}
		}
	}

	pool := []int{}
	if ranked, perr := s.rankingsStore.GetRankings(ctx, model.RankingByPowerScore, 50); perr == nil {
		for _, rb := range ranked {
			if rb.ID != int(boxerID) {
				pool = append(pool, rb.ID)
			}
		}
	}

	return goals.Snapshot{
		BoxerID:         boxerID,
		Archetype:       persona.Archetype,
		Aggression:      persona.Aggression,
		Discipline:      persona.Discipline,
		Ambition:        persona.Ambition,
		Caution:         persona.Caution,
		Potential:       persona.Potential,
		Wins:            boxer.Wins,
		Losses:          boxer.Losses,
		Draws:           boxer.Draws,
		Knockouts:       boxer.Knockouts,
		Rank:            rank,
		Strength:        boxer.Strength,
		Defense:         boxer.Defense,
		Agility:         boxer.Agility,
		ConsecutiveWins: consecutive,
		DefeatedBoxerID: defeated,
		RivalPool:       pool,
		MinActive:       s.minActive,
		MaxActive:       s.maxActive,
		MaxAge:          s.maxAge,
		Seed:            ai.SeedAt(boxerID, domain.FromTime(now)),
		Now:             domain.FromTime(now),
	}, nil
}

// goalTransition is one active goal resolved by an evaluation pass.
type goalTransition struct {
	id     int
	goal   model.Goal
	status model.GoalStatus
	note   string
}

// insertSelection persists a fresh selection inside the caller's transaction:
// any still-active goal of the same type is first abandoned as superseded,
// then the new goal is inserted (one-shot lifecycle keeps exactly one live
// goal per type).
func (s *GoalService) insertSelection(ctx context.Context, tx *sql.Tx, boxerID int, active []model.Goal, resolved map[int]bool, sel []model.Goal, now time.Time) error {
	for _, selGoal := range sel {
		for _, a := range active {
			if a.Type != selGoal.Type || resolved[a.ID] {
				continue
			}
			if err := s.goalStore.ResolveTx(ctx, tx, a.ID, model.GoalAbandoned, "superseded by re-selection", now); err != nil &&
				!errors.Is(err, store.ErrGoalAlreadyResolved) {
				return err
			}
			resolved[a.ID] = true
		}
		if _, err := s.goalStore.InsertTx(ctx, tx, boxerID, selGoal, now); err != nil {
			return err
		}
	}
	return nil
}

// OnFightCompleted evaluates the boxer's active goals after the fight with
// fightID, resolves any that the result satisfies, re-selects when the active
// set drops below minActive, and appends the ai_decisions log row — all in
// one transaction. Non-AI boxers (no persona) are a no-op; reprocessing the
// same fight is a no-op (idempotency guard on the decision log).
func (s *GoalService) OnFightCompleted(ctx context.Context, boxerID domain.BoxerID, fightID int, now time.Time) error {
	if _, err := s.personaStore.GetByBoxerID(ctx, int(boxerID)); errors.Is(err, store.ErrPersonaNotFound) {
		s.logger.Info("Post-fight goal evaluation for non-AI boxer, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	} else if err != nil {
		return fmt.Errorf("fetch persona for boxer %d: %w", boxerID, err)
	}

	// DefeatedBoxerID feeds rival_challenge; it is set only when this boxer
	// won the triggering fight.
	var defeated *int
	if fight, ferr := s.fightStore.GetByID(ctx, domain.FightID(fightID)); ferr == nil && fight != nil &&
		fight.WinnerID != nil && *fight.WinnerID == int(boxerID) {
		opp := fight.Boxer2ID
		if int(boxerID) == fight.Boxer2ID {
			opp = fight.Boxer1ID
		}
		defeated = &opp
	} else if ferr != nil {
		s.logger.Warn("Fight missing for post-fight goal evaluation",
			"boxer_id", int(boxerID), "fight_id", fightID, "error", ferr.Error())
	}

	snapshot, err := s.buildSnapshot(ctx, boxerID, now, defeated)
	if err != nil {
		return fmt.Errorf("build goal snapshot for boxer %d: %w", boxerID, err)
	}

	active, err := s.goalStore.GetActive(ctx, int(boxerID))
	if err != nil {
		return fmt.Errorf("load active goals for boxer %d: %w", boxerID, err)
	}

	var transitions []goalTransition
	resolved := map[int]bool{}
	for _, g := range active {
		status, note := goals.Evaluate(g, snapshot)
		if status == model.GoalActive {
			continue
		}
		transitions = append(transitions, goalTransition{id: g.ID, goal: g, status: status, note: note})
		resolved[g.ID] = true
	}

	// Re-select when the active set drops below the floor; the fresh goals
	// fill up to maxActive total.
	selGoals := []model.Goal{}
	remaining := len(active) - len(transitions)
	if remaining < s.minActive {
		sel := goals.Select(snapshot)
		if trim := s.maxActive - remaining; trim < len(sel) {
			sel = sel[:trim]
		}
		selGoals = sel
	}

	resolvedList := make([]map[string]any, 0, len(transitions))
	for _, t := range transitions {
		resolvedList = append(resolvedList, map[string]any{
			"id": t.id, "type": t.goal.Type, "status": string(t.status), "note": t.note,
		})
	}
	selectedList := make([]map[string]any, 0, len(selGoals))
	for _, g := range selGoals {
		selectedList = append(selectedList, map[string]any{
			"type": g.Type, "params": g.Params, "priority": g.Priority,
		})
	}

	rec := ai.DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     domain.FromTime(now),
		Subsystem:     ai.SubsystemGoals,
		EngineVersion: ai.VersionGoals,
		Seed:          snapshot.Seed,
		Action:        "post_fight",
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"fight_id": fightID,
			"resolved": resolvedList,
			"selected": selectedList,
		},
	}

	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		recorded, gerr := s.decisions.RecordedForTx(ctx, tx, string(ai.SubsystemGoals), int(boxerID), "fight_id", strconv.Itoa(fightID))
		if gerr != nil {
			return gerr
		}
		if recorded {
			return errGoalsSkipped
		}
		for _, t := range transitions {
			if rerr := s.goalStore.ResolveTx(ctx, tx, t.id, t.status, t.note, now); rerr != nil &&
				!errors.Is(rerr, store.ErrGoalAlreadyResolved) {
				return rerr
			}
		}
		if len(selGoals) > 0 {
			if err := s.insertSelection(ctx, tx, int(boxerID), active, resolved, selGoals, now); err != nil {
				return err
			}
		}
		// MAT-181: each achieved goal becomes a world event in the same
		// transaction (idempotent via the decision-log guard above).
		if s.worldEvents != nil {
			for _, t := range transitions {
				if t.status != model.GoalAchieved {
					continue
				}
				ev := world.Event{
					Type:       world.EventGoalAchieved,
					Importance: world.ImportanceMinor, // ADR-010 §7: goal table reserved, minor for now
					ActorID:    int(boxerID),
					FightID:    fightID,
					Data: map[string]any{
						"goal_type": string(t.goal.Type),
						"note":      t.note,
					},
					OccurredAt: now,
				}
				id, werr := s.worldEvents.InsertTx(ctx, tx, ev)
				if werr != nil {
					return werr
				}
				// News is filtered by importance (minor → no-op today); kept
				// here uniformly in case goal importance is raised (MAT-192).
				if s.newsEmitter != nil {
					if err := s.newsEmitter.EmitTx(ctx, tx, id, ev); err != nil {
						return err
					}
				}
			}
		}
		return nil
	})

	if errors.Is(recordErr, errGoalsSkipped) {
		s.logger.Info("Post-fight goal decision already recorded, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	}
	if recordErr != nil {
		return fmt.Errorf("apply post-fight goals for boxer %d: %w", boxerID, recordErr)
	}

	s.logger.Info("Post-fight goal evaluation applied",
		"boxer_id", int(boxerID),
		"fight_id", fightID,
		"resolved", len(transitions),
		"selected", len(selGoals))
	return nil
}

// SelectInitialForBoxer seeds an AI boxer's initial goal set (seeding path,
// MAT-184). Non-AI boxers (no persona) are a no-op. Re-running for the same
// anchor is a no-op via the decision log.
func (s *GoalService) SelectInitialForBoxer(ctx context.Context, boxerID domain.BoxerID, now time.Time) error {
	if _, err := s.personaStore.GetByBoxerID(ctx, int(boxerID)); errors.Is(err, store.ErrPersonaNotFound) {
		s.logger.Info("Initial goal selection for non-AI boxer, skipping",
			"boxer_id", int(boxerID))
		return nil
	} else if err != nil {
		return fmt.Errorf("fetch persona for boxer %d: %w", boxerID, err)
	}

	snapshot, err := s.buildSnapshot(ctx, boxerID, now, nil)
	if err != nil {
		return fmt.Errorf("build goal snapshot for boxer %d: %w", boxerID, err)
	}

	active, err := s.goalStore.GetActive(ctx, int(boxerID))
	if err != nil {
		return fmt.Errorf("load active goals for boxer %d: %w", boxerID, err)
	}

	selGoals := goals.Select(snapshot)
	selectedList := make([]map[string]any, 0, len(selGoals))
	for _, g := range selGoals {
		selectedList = append(selectedList, map[string]any{
			"type": g.Type, "params": g.Params, "priority": g.Priority,
		})
	}

	anchor := now.Format(time.RFC3339)
	rec := ai.DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     domain.FromTime(now),
		Subsystem:     ai.SubsystemGoals,
		EngineVersion: ai.VersionGoals,
		Seed:          snapshot.Seed,
		Action:        "select",
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"now_ts":   anchor,
			"selected": selectedList,
		},
	}

	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		recorded, gerr := s.decisions.RecordedForTx(ctx, tx, string(ai.SubsystemGoals), int(boxerID), "now_ts", anchor)
		if gerr != nil {
			return gerr
		}
		if recorded {
			return errGoalsSkipped
		}
		return s.insertSelection(ctx, tx, int(boxerID), active, map[int]bool{}, selGoals, now)
	})

	if errors.Is(recordErr, errGoalsSkipped) {
		s.logger.Info("Initial goal selection already recorded, skipping",
			"boxer_id", int(boxerID))
		return nil
	}
	if recordErr != nil {
		return fmt.Errorf("apply initial goals for boxer %d: %w", boxerID, recordErr)
	}

	s.logger.Info("Initial goal selection applied",
		"boxer_id", int(boxerID), "selected", len(selGoals))
	return nil
}
