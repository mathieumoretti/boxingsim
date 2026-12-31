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
	"github.com/mormm/boxing/internal/milestones"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/news"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// errMilestoneSkipped is an internal sentinel: the decision for this anchor is
// already recorded (log row exists), so the reprocessed call is a no-op.
var errMilestoneSkipped = errors.New("milestone decision already recorded")

// MilestoneService drives the MAT-199 career-milestone pipeline: after each
// executed fight it detects the milestones one AI boxer crossed (first win,
// first KO, streak, loss to higher-ranked), persists them with their world
// events and the forensic decision row in one transaction. Non-AI boxers,
// retired boxers and draws are no-ops; reprocessing the same fight is a no-op
// (decision-log anchor guard + UNIQUE(boxer_id, kind) table guard).
type MilestoneService struct {
	boxerStore     *store.BoxerStore
	personaStore   *store.PersonaStore
	fightStore     *store.FightStore
	milestoneStore *store.MilestoneStore
	decisions      *DecisionService
	worldEvents    *store.WorldEventStore // MAT-181 (nil = recording disabled)
	newsEmitter    *news.Emitter          // MAT-192 (nil = disabled)
	logger         logger.Logger
}

// SetWorldEvents enables world-event recording for milestones (MAT-181).
func (s *MilestoneService) SetWorldEvents(wes *store.WorldEventStore) {
	s.worldEvents = wes
}

// SetNewsEmitter enables news generation for milestones (MAT-192). nil (or
// never called) = disabled. The emitter no-ops on event types without a
// template, which is every milestone kind until MAT-206 adds them.
func (s *MilestoneService) SetNewsEmitter(em *news.Emitter) { s.newsEmitter = em }

// NewMilestoneService returns a MilestoneService.
func NewMilestoneService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	personaStore *store.PersonaStore,
	fightStore *store.FightStore,
	milestoneStore *store.MilestoneStore,
	lg logger.Logger,
) *MilestoneService {
	return &MilestoneService{
		boxerStore:     boxerStore,
		personaStore:   personaStore,
		fightStore:     fightStore,
		milestoneStore: milestoneStore,
		decisions:      NewDecisionService(db),
		logger:         lg,
	}
}

// OnFightCompleted detects and persists the career milestones boxer crossed in
// the fight with fightID. The boxer row is already post-fight when this runs
// (the simulator committed it), so pre-fight counts are reconstructed by
// undoing this fight's contribution.
func (s *MilestoneService) OnFightCompleted(ctx context.Context, boxerID domain.BoxerID, fightID int, now time.Time) error {
	if _, err := s.personaStore.GetByBoxerID(ctx, int(boxerID)); errors.Is(err, store.ErrPersonaNotFound) {
		s.logger.Info("Post-fight milestone detection for non-AI boxer, skipping",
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
		s.logger.Info("Post-fight milestone detection for retired boxer, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	}

	fight, err := s.fightStore.GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		return fmt.Errorf("fetch fight %d: %w", fightID, err)
	}

	// Draws produce no milestones (the detector returns nothing for them); the
	// decision row is still recorded so the one-row-per-fight anchor guard stays
	// consistent with the goal/setback services.
	draw := fight.WinnerID == nil
	won := !draw && *fight.WinnerID == int(boxerID)
	byKO := won && boolField(fight.Data, "is_knockout")

	in, err := s.buildInput(ctx, boxer, fight, won, byKO)
	if err != nil {
		return fmt.Errorf("build milestone input for boxer %d: %w", boxerID, err)
	}
	detected := milestones.Detect(in, won, byKO, draw)

	milestoneList := make([]map[string]any, 0, len(detected))
	for _, m := range detected {
		milestoneList = append(milestoneList, map[string]any{"kind": m.Kind, "streak": m.Streak})
	}

	rec := ai.DecisionRecord{
		BoxerID:       boxerID,
		DecidedAt:     domain.FromTime(now),
		Subsystem:     ai.SubsystemMilestones,
		EngineVersion: milestones.Version,
		Seed:          ai.SeedAt(boxerID, domain.FromTime(now)),
		Action:        "post_fight",
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"fight_id":   fightID,
			"milestones": milestoneList,
		},
	}

	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		recorded, derr := s.decisions.RecordedForTx(ctx, tx, string(ai.SubsystemMilestones), int(boxerID), "fight_id", strconv.Itoa(fightID))
		if derr != nil {
			return derr
		}
		if recorded {
			return errMilestoneSkipped
		}
		for _, m := range detected {
			if ierr := s.milestoneStore.InsertTx(ctx, tx, int(boxerID), m.Kind, m.Streak, fightID, now); ierr != nil {
				if errors.Is(ierr, store.ErrMilestoneAlreadyRecorded) {
					// Defensive second guard: the kind was recorded by an earlier
					// path; skip this row but keep the transaction consistent.
					s.logger.Info("Milestone kind already recorded, skipping row",
						"boxer_id", int(boxerID), "fight_id", fightID, "kind", m.Kind)
					continue
				}
				return ierr
			}
			// MAT-181: each newly recorded milestone becomes a world event in the
			// same transaction (idempotent via the decision-log guard above).
			if s.worldEvents != nil {
				ev := world.Event{
					Type:       world.EventCareerMilestone,
					Importance: world.Classify(world.ImportanceRules{}, world.EventCareerMilestone, nil),
					ActorID:    int(boxerID),
					TargetID:   opponentIDFor(fight, int(boxerID)),
					FightID:    fightID,
					Data: map[string]any{
						"kind":   m.Kind,
						"streak": m.Streak,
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
		}
		return nil
	})

	if errors.Is(recordErr, errMilestoneSkipped) {
		s.logger.Info("Post-fight milestone decision already recorded, skipping",
			"boxer_id", int(boxerID), "fight_id", fightID)
		return nil
	}
	if recordErr != nil {
		return fmt.Errorf("apply post-fight milestones for boxer %d: %w", boxerID, recordErr)
	}

	s.logger.Info("Post-fight milestone detection applied",
		"boxer_id", int(boxerID),
		"fight_id", fightID,
		"milestones", len(detected))
	return nil
}

// buildInput reconstructs the detector's pre-fight facts from the post-fight
// boxer row and the fight record. Pre-ranks come from fights.data exactly as
// the setback service reads them (missing keys degrade to 0 = unranked).
func (s *MilestoneService) buildInput(ctx context.Context, boxer *model.Boxer, fight *model.Fight, won, byKO bool) (milestones.Input, error) {
	winsBefore := boxer.Wins
	if won {
		winsBefore--
	}
	lossesBefore := boxer.Losses
	if !won && fight.WinnerID != nil {
		lossesBefore--
	}
	knockoutsBefore := boxer.Knockouts
	if byKO {
		knockoutsBefore--
	}

	// Streak INCLUDING this fight: count leading wins in the completed history,
	// skipping the current fight (the row is already committed).
	consecutive := 0
	if fights, ferr := s.fightStore.GetByBoxer(ctx, domain.BoxerID(boxer.ID), 100); ferr == nil {
		skippedCurrent := false
		for _, f := range fights { // newest first (scheduled_time DESC)
			if f.Status != model.FightStatusCompleted {
				continue
			}
			if !skippedCurrent && f.ID == fight.ID {
				skippedCurrent = true
				continue
			}
			if f.WinnerID != nil && *f.WinnerID == int(boxer.ID) {
				consecutive++
			} else {
				break
			}
		}
	}

	// Rank gap: > 0 when the opponent was ranked higher (lower number) pre-fight.
	pre1, _ := paramInt(fight.Data["boxer1_pre_rank"])
	pre2, _ := paramInt(fight.Data["boxer2_pre_rank"])
	myPre, oppPre := pre1, pre2
	if fight.Boxer2ID == int(boxer.ID) {
		myPre, oppPre = pre2, pre1
	}
	gap := 0
	if myPre > 0 && oppPre > 0 && oppPre < myPre {
		gap = myPre - oppPre
	}

	return milestones.Input{
		WinsBefore:        winsBefore,
		LossesBefore:      lossesBefore,
		Knockouts:         knockoutsBefore,
		RankGapToOpponent: gap,
		ConsecutiveWins:   consecutive,
	}, nil
}

// opponentIDFor returns the other participant's id (0 when unknown).
func opponentIDFor(fight *model.Fight, boxerID int) int {
	if fight.Boxer1ID == boxerID {
		return fight.Boxer2ID
	}
	return fight.Boxer1ID
}

// boolField reads a boolean from fight event data, defaulting to false.
func boolField(m map[string]any, key string) bool {
	v, ok := m[key].(bool)
	return ok && v
}
