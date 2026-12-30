package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/mormm/boxing/internal/ai"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/news"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/setbacks"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// errSetbackSkipped is the internal sentinel: this boxer's setback decision
// for the fight is already recorded, so the reprocessed call is a no-op.
var errSetbackSkipped = errors.New("setback decision already recorded")

const (
	setbackAvoidWindowDays   = 28 // base high-risk-avoidance window in game days
	setbackAvoidExtendedDays = 56 // extended window when the losses>=3 slide fires
	comebackGoalPriorityBase = 0.6
)

// SetbackService applies the MAT-198 post-fight setback pipeline for one AI
// boxer: peak-rank tracking, deterministic setback classification and reaction
// application (goal revision, temporary high-risk avoidance), the bounded
// comeback gate, and the forensic ai_decisions log row — all in one
// transaction. Reprocessing the same fight is a no-op (idempotency guard on
// the decision log plus the UNIQUE(boxer_id, fight_id) audit constraint).
type SetbackService struct {
	boxerStore    *store.BoxerStore
	personaStore  *store.PersonaStore
	fightStore    *store.FightStore
	rankingsStore *store.RankingsStore
	goalStore     *store.GoalStore
	setbackStore  *store.SetbackStore
	decisions     *DecisionService
	logger        logger.Logger
	worldEvents   *store.WorldEventStore // MAT-181 (nil = recording disabled)
	newsEmitter   *news.Emitter          // MAT-192 (nil = disabled)
}

// SetWorldEvents enables world-event recording for comebacks (MAT-181).
func (s *SetbackService) SetWorldEvents(wes *store.WorldEventStore) { s.worldEvents = wes }

// SetNewsEmitter enables news generation for comeback events (MAT-192); the
// event's minor importance keeps the feed quiet, but it is wired uniformly.
func (s *SetbackService) SetNewsEmitter(em *news.Emitter) { s.newsEmitter = em }

// NewSetbackService returns a SetbackService over db and its stores.
func NewSetbackService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	personaStore *store.PersonaStore,
	fightStore *store.FightStore,
	rankingsStore *store.RankingsStore,
	goalStore *store.GoalStore,
	setbackStore *store.SetbackStore,
	lg logger.Logger,
) *SetbackService {
	return &SetbackService{
		boxerStore:    boxerStore,
		personaStore:  personaStore,
		fightStore:    fightStore,
		rankingsStore: rankingsStore,
		goalStore:     goalStore,
		setbackStore:  setbackStore,
		decisions:     NewDecisionService(db),
		logger:        lg,
	}
}

// buildBuildRecordGoals returns the hand-built "build record" replacement set
// for a goal-revision setback (MAT-198): a record_target padding the wins by
// ambition and a skill_target on the weakest measured stat. The formulas are
// the same as internal/goals.Select — extracted here WITHOUT touching the pure
// engine or its golden tests; rank-target ambitions are simply not recreated,
// and normal GoalService re-selection replenishes them later per min-active.
func buildBuildRecordGoals(wins int, strength, defense, agility, discipline, ambition float64) []model.Goal {
	return []model.Goal{
		{
			Type:     "record_target",
			Params:   map[string]any{"wins": wins + 5 + int(ambition/20)},
			Priority: 0.4 + ambition/200,
		},
		{
			Type:     "skill_target",
			Params:   skillTargetParams(strength, defense, agility, discipline),
			Priority: 0.4 + discipline/200,
		},
	}
}

// skillTargetParams mirrors goals.Select's weakest-stat rule (ties resolve to
// strength, then defense — strict < comparisons).
func skillTargetParams(strength, defense, agility, discipline float64) map[string]any {
	stat, val := "strength", strength
	if defense < val {
		stat, val = "defense", defense
	}
	if agility < val {
		stat, val = "agility", agility
	}
	return map[string]any{"stat": stat, "value": val + 10 + float64(int(discipline/10))}
}

// OnFightCompleted runs the full post-fight setback pipeline for one boxer:
// peak-rank update, setback detection + reaction application (idempotent per
// fight), then the comeback gate — all inside DecisionService.Record. Non-AI
// boxers (no persona) and retired boxers are no-ops; reprocessing is a no-op.
func (s *SetbackService) OnFightCompleted(ctx context.Context, boxerID domain.BoxerID, fightID int, now time.Time) error {
	persona, err := s.personaStore.GetByBoxerID(ctx, int(boxerID))
	if errors.Is(err, store.ErrPersonaNotFound) {
		s.logger.Info("Post-fight setback processing for non-AI boxer, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	} else if err != nil {
		return fmt.Errorf("fetch persona for boxer %d: %w", boxerID, err)
	}

	boxer, err := s.boxerStore.GetByID(ctx, boxerID)
	if err != nil {
		return fmt.Errorf("fetch boxer %d: %w", boxerID, err)
	}
	if boxer.IsRetired() {
		s.logger.Info("Post-fight setback processing for retired boxer, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	}

	fight, err := s.fightStore.GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		return fmt.Errorf("fetch fight %d: %w", fightID, err)
	}
	// Only the loser of a decided fight processes setbacks; draws and wins are
	// not losses — no setback pipeline work at all for them (no decision row).
	lost := fight.WinnerID != nil && *fight.WinnerID != int(boxerID)
	if !lost {
		s.logger.Info("Post-fight setback processing: boxer did not lose, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	}

	rank := 0
	if pos, rerr := s.rankingsStore.GetRankingByPosition(ctx, int(boxerID), model.RankingByPowerScore); rerr == nil && pos != nil {
		rank = pos.Rank
	}

	in, err := s.assembleSetbackInput(ctx, boxer, fight, lost, persona)
	if err != nil {
		return fmt.Errorf("assemble setback input for boxer %d: %w", boxerID, err)
	}
	outcome := setbacks.Evaluate(in)

	// Read once for the comeback gate; ranks/persona do not change between
	// these reads and the effect within one worker pass.
	priorAmbitionGoal, err := s.goalStore.HasResolvedRankGoalBelow(ctx, int(boxerID), rank)
	if err != nil {
		return fmt.Errorf("check prior ambition goal for boxer %d: %w", boxerID, err)
	}

	rec := ai.DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     domain.FromTime(now),
		Subsystem:     ai.SubsystemSetbacks,
		EngineVersion: setbacks.Version,
		Seed:          ai.SeedAt(boxerID, domain.FromTime(now)),
		Action:        "post_fight",
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"fight_id": fightID,
		},
	}

	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		recorded, derr := s.decisions.RecordedForTx(ctx, tx, string(ai.SubsystemSetbacks), int(boxerID), "fight_id", strconv.Itoa(fightID))
		if derr != nil {
			return derr
		}
		if recorded {
			return errSetbackSkipped
		}

		// Peak-rank update BEFORE setback detection (MAT-198 §4: the peak must
		// reflect any better rank before this fight is processed). Improves-only.
		if rank > 0 {
			if _, perr := s.setbackStore.UpdatePeakRankTx(ctx, tx, int(boxerID), rank); perr != nil {
				return perr
			}
		}

		appliedReactions := []string{}
		if outcome.Type != "" {
			// Audit row: the UNIQUE(boxer_id, fight_id) constraint is a defensive
			// second idempotency guard; on conflict treat as already-processed.
			if ierr := s.setbackStore.InsertTx(ctx, tx, int(boxerID), fightID, outcome.Type, now); ierr != nil {
				if errors.Is(ierr, store.ErrSetbackAlreadyRecorded) {
					return errSetbackSkipped
				}
				return ierr
			}
			var aerr error
			appliedReactions, aerr = s.applyReactions(ctx, tx, boxer, persona, outcome.Reactions, now)
			if aerr != nil {
				return aerr
			}
		}

		// Comeback gate: at most once ever (decision anchor "comeback"), folded
		// into this same decision row to keep the one-row-per-fight invariant.
		comeback, cerr := s.runComebackGate(ctx, tx, boxerID, persona, boxer, rank, fightID, priorAmbitionGoal, now)
		if cerr != nil {
			return cerr
		}

		rec.Inputs["setback_type"] = outcome.Type
		rec.Inputs["reactions_applied"] = appliedReactions
		if comeback.Fired {
			rec.Inputs["comeback_anchor"] = "comeback"
			rec.Inputs["comeback"] = map[string]any{"fired": true, "target": comeback.TargetRank}
		}
		return nil
	})

	if errors.Is(recordErr, errSetbackSkipped) {
		s.logger.Info("Post-fight setback decision already recorded, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	}
	if recordErr != nil {
		return fmt.Errorf("apply post-fight setbacks for boxer %d: %w", boxerID, recordErr)
	}

	s.logger.Info("Post-fight setback processing applied",
		"boxer_id", int(boxerID), "fight_id", fightID, "setback_type", outcome.Type)
	return nil
}

// assembleSetbackInput builds the pure engine input from stores: the fight's
// own stored pre-ranks (written by the fight simulator into fights.data as
// boxer1_pre_rank/boxer2_pre_rank; missing keys degrade to 0 = unranked), the
// win streak before this fight, and total losses after it.
func (s *SetbackService) assembleSetbackInput(ctx context.Context, boxer *model.Boxer, fight *model.Fight, lost bool, persona model.Persona) (setbacks.Input, error) {
	pre1, ok1 := paramInt(fight.Data["boxer1_pre_rank"])
	if !ok1 {
		pre1 = 0
	}
	pre2, ok2 := paramInt(fight.Data["boxer2_pre_rank"])
	if !ok2 {
		pre2 = 0
	}
	in := setbacks.Input{
		Lost:       lost,
		Ambition:   persona.Ambition,
		Caution:    persona.Caution,
		Discipline: persona.Discipline,
	}
	if fight.Boxer1ID == int(boxer.ID) {
		in.LoserPreRank = pre1  // this boxer is boxer1
		in.WinnerPreRank = pre2 // opponent of boxer1
	} else {
		in.LoserPreRank = pre2
		in.WinnerPreRank = pre1
	}

	// Streak before the fight: leading wins in the boxer's completed history,
	// excluding the just-completed fight (newest first).
	streakBefore := 0
	if fights, ferr := s.fightStore.GetByBoxer(ctx, domain.BoxerID(boxer.ID), 100); ferr == nil {
		skippedCurrent := false
		for _, f := range fights {
			if f.Status != model.FightStatusCompleted {
				continue
			}
			if !skippedCurrent && f.ID == fight.ID {
				skippedCurrent = true
				continue
			}
			if f.WinnerID != nil && *f.WinnerID == int(boxer.ID) {
				streakBefore++
			} else {
				break
			}
		}
	}
	in.StreakBeforeFight = streakBefore
	in.TotalLossesAfter = boxer.Losses // the fight tx already incremented losses for the loser
	return in, nil
}

// applyReactions applies the engine's emitted reactions inside the caller's
// transaction and returns their branch ids for the decision log.
func (s *SetbackService) applyReactions(ctx context.Context, tx *sql.Tx, boxer *model.Boxer, persona model.Persona, reactions []setbacks.Reaction, now time.Time) ([]string, error) {
	applied := make([]string, 0, len(reactions))
	extendAvoidance := false
	doGoalRevision := false
	hasAvoidance := false
	for _, r := range reactions {
		switch r.Branch {
		case setbacks.BranchGoalRevision:
			doGoalRevision = true
		case setbacks.BranchAvoidance:
			hasAvoidance = true
		case setbacks.BranchTrainingNudge:
			// No store effect (spec §2 branch 3): the training-emphasis nudge
			// takes the goal-re-selection fallback — ConditionService's normal
			// re-selection handles it; the branch is logged only.
		case setbacks.BranchAcknowledgment:
			// No effect; acknowledged via the decision row only.
		}
		if r.AvoidExtend {
			extendAvoidance = true
		}
		applied = append(applied, r.Branch)
	}

	if doGoalRevision {
		active, err := s.goalStore.GetActive(ctx, int(boxer.ID))
		if err != nil {
			return nil, fmt.Errorf("load active goals for revision: %w", err)
		}
		for _, g := range active {
			if g.Type != "rank_target" {
				continue
			}
			if rerr := s.goalStore.ResolveTx(ctx, tx, g.ID, model.GoalAbandoned, "setback goal revision", now); rerr != nil &&
				!errors.Is(rerr, store.ErrGoalAlreadyResolved) {
				return nil, rerr
			}
		}
		replacement := buildBuildRecordGoals(
			boxer.Wins, boxer.Strength, boxer.Defense, boxer.Agility, persona.Discipline, persona.Ambition)
		for _, g := range replacement {
			if _, err := s.goalStore.InsertTx(ctx, tx, int(boxer.ID), g, now); err != nil {
				return nil, fmt.Errorf("insert build-record goal: %w", err)
			}
		}
	}

	if hasAvoidance {
		days := setbackAvoidWindowDays
		if extendAvoidance {
			days = setbackAvoidExtendedDays
		}
		until := now.Add(time.Duration(days) * 24 * time.Hour)
		if err := s.setbackStore.SetAvoidanceTx(ctx, tx, int(boxer.ID), until); err != nil {
			return nil, err
		}
	}

	return applied, nil
}

// comebackOutcome records whether the bounded comeback gate fired.
type comebackOutcome struct {
	Fired      bool
	TargetRank int
}

// runComebackGate evaluates the MAT-198 §4 comeback bounds inside the caller's
// transaction and, when they pass, inserts the comeback rank_target goal plus
// its world event (once per boxer ever, via the "comeback_anchor" decision key).
func (s *SetbackService) runComebackGate(
	ctx context.Context, tx *sql.Tx,
	boxerID domain.BoxerID, persona model.Persona, boxer *model.Boxer,
	currentRank int, fightID int, priorAmbitionGoal bool, now time.Time,
) (comebackOutcome, error) {
	recorded, err := s.decisions.RecordedForTx(ctx, tx, string(ai.SubsystemSetbacks), int(boxerID), "comeback_anchor", "comeback")
	if err != nil {
		return comebackOutcome{}, err
	}
	if recorded {
		return comebackOutcome{}, nil
	}

	var peakRank *int
	err = tx.QueryRowContext(ctx, `SELECT peak_rank FROM personas WHERE boxer_id = $1`, int(boxerID)).Scan(&peakRank)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return comebackOutcome{}, fmt.Errorf("read peak rank: %w", err)
	}
	peak := 0
	if peakRank != nil {
		peak = *peakRank
	}

	age := boxer.Age
	if boxer.AgeAsOf != nil {
		age = domain.AgeAt(boxer.Age, *boxer.AgeAsOf, now)
	}

	can := setbacks.CanComeback(setbacks.ComebackInput{
		Potential:            persona.Potential,
		Age:                  age,
		CurrentRank:          currentRank,
		PeakRank:             peak,
		HasPriorAmbitionGoal: priorAmbitionGoal,
	})
	if !can {
		return comebackOutcome{}, nil
	}

	target := int(math.Max(1, math.Floor(float64(peak)/2)))
	if _, err := s.goalStore.InsertTx(ctx, tx, int(boxerID), model.Goal{
		Type:     "rank_target",
		Params:   map[string]any{"criterion": "overall", "rank": target},
		Priority: comebackGoalPriorityBase + persona.Ambition/100,
	}, now); err != nil {
		return comebackOutcome{}, fmt.Errorf("insert comeback goal: %w", err)
	}

	if s.worldEvents != nil {
		ev := world.Event{
			Type:       world.EventGoalSetbackComeback,
			Importance: world.ImportanceMinor, // keeps MAT-202's news feed quiet by default
			ActorID:    int(boxerID),
			FightID:    fightID,
			Data: map[string]any{
				"prior_peak_rank": peak,
				"new_target":      target,
			},
			OccurredAt: now,
		}
		id, werr := s.worldEvents.InsertTx(ctx, tx, ev)
		if werr != nil {
			return comebackOutcome{}, werr
		}
		if s.newsEmitter != nil {
			if err := s.newsEmitter.EmitTx(ctx, tx, id, ev); err != nil {
				return comebackOutcome{}, err
			}
		}
	}

	return comebackOutcome{Fired: true, TargetRank: target}, nil
}
