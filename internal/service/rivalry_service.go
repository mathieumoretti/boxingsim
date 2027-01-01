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
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/news"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/rivalries"
	"github.com/mormm/boxing/internal/store"
	"github.com/mormm/boxing/internal/world"
)

// errRivalrySkipped is an internal sentinel: the decision for this fight is
// already recorded (log row exists), so the reprocessed call is a no-op.
var errRivalrySkipped = errors.New("rivalry decision already recorded")

// closeDecisionMinHealth is the v1 close-decision proxy: a non-KO decision
// where both boxers finished above this health counts as "close" (both went
// the distance with meaningful stamina). Pinned by the design doc; MAT-205.
const closeDecisionMinHealth = 25.0

// RivalryService drives the MAT-205 rivalry pipeline: after each executed
// fight it evaluates the pair-level rivalry rules (formation, rematch
// escalation, decay, expiry) and persists the outcome with its world events
// and forensic decision rows in one transaction. Non-AI participants, retired
// boxers and draws form no rivalry; reprocessing the same fight is a no-op
// (decision-log anchor guard + UNIQUE(boxer_a, boxer_b) table guard).
type RivalryService struct {
	boxerStore   *store.BoxerStore
	personaStore *store.PersonaStore
	fightStore   *store.FightStore
	rivalryStore *store.RivalryStore
	decisions    *DecisionService
	worldEvents  *store.WorldEventStore // MAT-181 (nil = recording disabled)
	newsEmitter  *news.Emitter          // MAT-192 (nil = disabled; no templates until MAT-206)
	logger       logger.Logger
}

// SetWorldEvents enables world-event recording for rivalries (MAT-181).
func (s *RivalryService) SetWorldEvents(wes *store.WorldEventStore) {
	s.worldEvents = wes
}

// SetNewsEmitter enables news generation for rivalry events. nil (or never
// called) = disabled. The emitter no-ops on event types without a template,
// which is every rivalry kind until MAT-206 adds them.
func (s *RivalryService) SetNewsEmitter(em *news.Emitter) { s.newsEmitter = em }

// NewRivalryService returns a RivalryService.
func NewRivalryService(
	db *sql.DB,
	boxerStore *store.BoxerStore,
	personaStore *store.PersonaStore,
	fightStore *store.FightStore,
	rivalryStore *store.RivalryStore,
	lg logger.Logger,
) *RivalryService {
	return &RivalryService{
		boxerStore:   boxerStore,
		personaStore: personaStore,
		fightStore:   fightStore,
		rivalryStore: rivalryStore,
		decisions:    NewDecisionService(db),
		logger:       lg,
	}
}

// OnFightCompleted evaluates the rivalry rules for the pair that fought in
// fightID. Called ONCE per fight (pair-level, unlike the per-boxer goal /
// milestone / setback services). The fight row is already post-simulation
// when this runs; anchors to the caller's game time.
func (s *RivalryService) OnFightCompleted(ctx context.Context, fightID int, now time.Time) error {
	fight, err := s.fightStore.GetByID(ctx, domain.FightID(fightID))
	if err != nil {
		return fmt.Errorf("fetch fight %d: %w", fightID, err)
	}

	a, b := fight.Boxer1ID, fight.Boxer2ID

	// Both participants must be AI boxers (persona existence is the AI signal).
	for _, id := range []int{a, b} {
		if _, err := s.personaStore.GetByBoxerID(ctx, id); errors.Is(err, store.ErrPersonaNotFound) {
			s.logger.Info("Rivalry evaluation skipped: non-AI boxer in fight",
				"boxer_id", id, "fight_id", fightID)
			return nil
		} else if err != nil {
			return fmt.Errorf("fetch persona for boxer %d: %w", id, err)
		}
	}

	// Neither participant may be retired.
	for _, id := range []int{a, b} {
		boxer, err := s.boxerStore.GetByID(ctx, domain.BoxerID(id))
		if err != nil {
			return fmt.Errorf("fetch boxer %d: %w", id, err)
		}
		if boxer.IsRetired() {
			s.logger.Info("Rivalry evaluation skipped: retired boxer in fight",
				"boxer_id", id, "fight_id", fightID)
			return nil
		}
	}

	draw := fight.WinnerID == nil

	// Existing rivalry between the pair (any state), if one exists.
	existing, err := s.rivalryStore.GetPair(ctx, a, b)
	if err != nil && !errors.Is(err, store.ErrRivalryNotFound) {
		return fmt.Errorf("fetch rivalry for pair (%d,%d): %w", a, b, err)
	}

	in := rivalries.Input{}
	var rematchCountDelta int
	if existing != nil {
		in.Rematch = true // the service only reaches here on a pair-fight
		fightsSince, ferr := s.pairFightsSince(ctx, a, b, existing.UpdatedGameAt)
		if ferr != nil {
			return fmt.Errorf("count pair fights since %s: %w", existing.UpdatedGameAt, ferr)
		}
		in.Existing = &rivalries.ExistingRivalry{
			Intensity:     existing.Intensity,
			State:         existing.State,
			CreatedGameAt: existing.CreatedGameAt,
			UpdatedGameAt: existing.UpdatedGameAt,
			FightsSince:   fightsSince,
		}
		rematchCountDelta = 1 // the pair met again regardless of outcome
	} else if !draw {
		in.CloseDecision = closeDecision(fight)
		in.BothRankedTop20 = bothRankedTop20(fight)
		winnerID := *fight.WinnerID
		loserPersona, perr := s.personaStore.GetByBoxerID(ctx, other(winnerID, a, b))
		if perr != nil {
			return fmt.Errorf("fetch loser persona: %w", perr)
		}
		in.WinnerID = winnerID
		in.LoserID = other(winnerID, a, b)
		in.IsKnockout = boolField(fight.Data, "is_knockout")
		in.LoserAggression = loserPersona.Aggression
		in.LoserDiscipline = loserPersona.Discipline
		in.LoserAmbition = loserPersona.Ambition
	}

	out := rivalries.Evaluate(in)

	// Decision anchor: one row per (boxer, fight) for BOTH participants so the
	// forensic log stays consistent with the per-boxer subsystems. Draws and
	// no-ops still record the anchor (Kind "" outcome).
	rec := ai.DecisionRecord{
		BoxerID:       domain.BoxerID(a),
		DecidedAt:     domain.FromTime(now),
		Subsystem:     ai.SubsystemRivalries,
		EngineVersion: rivalries.Version,
		Seed:          ai.SeedAt(domain.BoxerID(a), domain.FromTime(now)),
		Action:        "post_fight",
		Utilities:     map[string]float64{},
		Inputs: map[string]any{
			"fight_id":  fightID,
			"rule":      out.Rule,
			"intensity": out.Intensity,
		},
	}

	recordErr := s.decisions.Record(ctx, rec, func(ctx context.Context, tx *sql.Tx) error {
		recorded, derr := s.decisions.RecordedForTx(ctx, tx, string(ai.SubsystemRivalries), a, "fight_id", strconv.Itoa(fightID))
		if derr != nil {
			return derr
		}
		if recorded {
			return errRivalrySkipped
		}
		if derr := s.recordPairDecision(ctx, tx, b, now); derr != nil {
			return derr
		}
		return s.applyOutcome(ctx, tx, a, b, fightID, existing, out, rematchCountDelta, now)
	})

	if errors.Is(recordErr, errRivalrySkipped) {
		s.logger.Info("Rivalry decision already recorded, skipping",
			"boxer_id", a, "fight_id", fightID)
		return nil
	}
	if recordErr != nil {
		return fmt.Errorf("apply rivalry outcome for fight %d: %w", fightID, recordErr)
	}

	s.logger.Info("Rivalry pipeline applied",
		"fight_id", fightID, "kind", out.Kind, "rule", out.Rule, "intensity", out.Intensity)
	return nil
}

// applyOutcome mutates the rivalry table per the engine outcome and records
// the matching world event in the caller's transaction.
func (s *RivalryService) applyOutcome(
	ctx context.Context, tx *sql.Tx,
	a, b, fightID int,
	existing *store.Rivalry,
	out rivalries.Outcome,
	rematchCountDelta int,
	now time.Time,
) error {
	if out.Kind == "" {
		return nil
	}

	switch out.Kind {
	case rivalries.KindForm:
		if err := s.rivalryStore.InsertTx(ctx, tx, a, b, out.Intensity, now); err != nil {
			if errors.Is(err, store.ErrRivalryExists) {
				// Defensive second guard: concurrent pass already formed it.
				s.logger.Info("Rivalry already exists, skipping formation", "pair", fmt.Sprintf("(%d,%d)", a, b))
				return nil
			}
			return err
		}
	case rivalries.KindEscalate:
		newCount := existing.RematchCount + rematchCountDelta
		if err := s.rivalryStore.UpdateTx(ctx, tx, existing.ID, out.Intensity, newCount, store.RivalryStateActive, now); err != nil {
			return err
		}
	case rivalries.KindDecay:
		newCount := existing.RematchCount + rematchCountDelta
		if err := s.rivalryStore.UpdateTx(ctx, tx, existing.ID, out.Intensity, newCount, store.RivalryStateActive, now); err != nil {
			return err
		}
	case rivalries.KindExpire:
		if err := s.rivalryStore.UpdateTx(ctx, tx, existing.ID, existing.Intensity, existing.RematchCount, store.RivalryStateExpired, now); err != nil {
			return err
		}
	}

	if s.worldEvents == nil {
		return nil
	}
	evType := world.EventType("")
	switch out.Kind {
	case rivalries.KindForm:
		evType = world.EventRivalryFormed
	case rivalries.KindEscalate:
		evType = world.EventRivalryEscalated
	case rivalries.KindExpire:
		evType = world.EventRivalryExpired
	default:
		return nil // decay is a state change, not a headline event
	}
	lo, hi := minMax(a, b)
	ev := world.Event{
		Type:       evType,
		Importance: world.Classify(world.DefaultImportanceRules, evType, nil),
		ActorID:    lo,
		TargetID:   hi,
		FightID:    fightID,
		Data: map[string]any{
			"intensity": out.Intensity,
			"rule":      out.Rule,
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
	return nil
}

// recordPairDecision writes the forensic decision row for the second
// participant (the pair-level anchor is per boxer, mirroring how each
// per-boxer subsystem records one row per processed boxer). The caller's tx
// logs the first record after this effect runs; both rows share it.
func (s *RivalryService) recordPairDecision(ctx context.Context, tx *sql.Tx, boxerID int, now time.Time) error {
	rec := ai.DecisionRecord{
		BoxerID:       domain.BoxerID(boxerID),
		DecidedAt:     domain.FromTime(now),
		Subsystem:     ai.SubsystemRivalries,
		EngineVersion: rivalries.Version,
		Seed:          ai.SeedAt(domain.BoxerID(boxerID), domain.FromTime(now)),
		Action:        "post_fight",
		Utilities:     map[string]float64{},
	}
	_, err := s.decisions.store.LogTx(ctx, tx, rec)
	return err
}

// pairFightsSince counts completed fights between the pair after `since`,
// excluding fights at-or-before the rivalry's last update (the current fight
// is included when it is later than `since`).
func (s *RivalryService) pairFightsSince(ctx context.Context, a, b int, since time.Time) (int, error) {
	fights, err := s.fightStore.GetByBoxer(ctx, domain.BoxerID(a), 200)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, f := range fights {
		if f == nil || f.Status != model.FightStatusCompleted {
			continue
		}
		isPair := (f.Boxer1ID == a && f.Boxer2ID == b) || (f.Boxer1ID == b && f.Boxer2ID == a)
		if !isPair {
			continue
		}
		ref := f.EndTime
		if ref == nil || ref.After(since) {
			count++
		}
	}
	return count, nil
}

// closeDecision is the v1 proxy: non-KO decision with both boxers' stored
// health above the floor (the simulator writes boxer1_health/boxer2_health).
func closeDecision(fight *model.Fight) bool {
	if boolField(fight.Data, "is_knockout") {
		return false
	}
	h1, ok1 := floatField(fight.Data, "boxer1_health")
	h2, ok2 := floatField(fight.Data, "boxer2_health")
	return ok1 && ok2 && h1 > closeDecisionMinHealth && h2 > closeDecisionMinHealth
}

// bothRankedTop20 reports whether the fight's stored pre-fight power-score
// ranks place BOTH boxers in (0, 20].
func bothRankedTop20(fight *model.Fight) bool {
	r1, ok1 := intFromAny(fight.Data["boxer1_pre_rank"])
	r2, ok2 := intFromAny(fight.Data["boxer2_pre_rank"])
	return ok1 && ok2 && r1 > 0 && r1 <= 20 && r2 > 0 && r2 <= 20
}

// other returns the participant id that is not exclude.
func other(id, a, b int) int {
	if a == id {
		return b
	}
	return a
}

// floatField reads a float64 from fight data (JSON numbers decode as
// float64), reporting presence.
func floatField(m map[string]any, key string) (float64, bool) {
	v, ok := m[key].(float64)
	return v, ok
}

// intFromAny normalizes the numeric types JSON/JSONB decoding can produce
// into an int.
func intFromAny(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	default:
		return 0, false
	}
}

// minMax returns (lower, higher) of two ids.
func minMax(x, y int) (int, int) {
	if x < y {
		return x, y
	}
	return y, x
}
