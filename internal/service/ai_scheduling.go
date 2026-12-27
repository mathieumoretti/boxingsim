package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mormm/boxing/internal/availability"
	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
	"github.com/mormm/boxing/internal/platform/config"
	"github.com/mormm/boxing/internal/platform/logger"
	"github.com/mormm/boxing/internal/store"
)

// Skip reasons returned by AISchedulingService.Schedule (a skip is an
// expected, non-error outcome — mirrors MatchmakingService.Run).
const (
	SkipNotReady      = "not_ready"
	SkipConflict      = "conflict"
	SkipAlreadyBooked = "already_booked"
	SkipMinGap        = "min_gap"
	SkipMaxConcurrent = "max_concurrent"
	SkipCapReached    = "cap_reached"
)

// PacingInput is the pure decision input for the AI fight-scheduling pacing
// rules (MAT-190). All times are game time.
type PacingInput struct {
	MinGapDays        int
	MaxConcurrent     int
	MaxTotalScheduled int
	ScheduledTime     time.Time // the proposed fight time (game time)
	SubjectLastFight  time.Time // subject's most recent non-cancelled fight; zero if none
	OpponentLastFight time.Time // opponent's most recent; zero if none
	SubjectUpcoming   int       // subject's scheduled/in_progress fight count
	OpponentUpcoming  int
	TotalScheduled    int // world-wide scheduled fights
}

// PacingDecision applies the AI fight-scheduling pacing rules (MAT-190).
// It is pure and deterministic. It returns (ok, reason); reason is "" when ok
// and one of the Skip* reasons otherwise. Check order: min_gap, then
// max_concurrent, then cap — the first miss wins.
func PacingDecision(in PacingInput) (bool, string) {
	gap := time.Duration(in.MinGapDays) * 24 * time.Hour
	if !in.SubjectLastFight.IsZero() && in.ScheduledTime.Sub(in.SubjectLastFight) < gap {
		return false, SkipMinGap
	}
	if !in.OpponentLastFight.IsZero() && in.ScheduledTime.Sub(in.OpponentLastFight) < gap {
		return false, SkipMinGap
	}
	if in.SubjectUpcoming >= in.MaxConcurrent {
		return false, SkipMaxConcurrent
	}
	if in.OpponentUpcoming >= in.MaxConcurrent {
		return false, SkipMaxConcurrent
	}
	if in.TotalScheduled >= in.MaxTotalScheduled {
		return false, SkipCapReached
	}
	return true, ""
}

// AISchedulingService books AI-vs-AI fights (MAT-190). It owns the atomic,
// guarded, idempotent booking primitive (Schedule) that the autonomous worker
// driver (EnsureEvents, MAT-190) calls. It never touches player booking.
type AISchedulingService struct {
	matchmaking *MatchmakingService
	boxerStore  *store.BoxerStore
	fightStore  *store.FightStore
	eventStore  *store.ScheduledEventStore
	db          *sql.DB
	cfg         config.AISchedulingConfig
	lg          logger.Logger
}

// NewAISchedulingService constructs an AISchedulingService. matchmaking is the
// MAT-189 engine consumed by the autonomous driver; Schedule itself does not
// call it, so a nil value is safe for booking-only use.
func NewAISchedulingService(
	matchmaking *MatchmakingService,
	boxerStore *store.BoxerStore,
	fightStore *store.FightStore,
	eventStore *store.ScheduledEventStore,
	db *sql.DB,
	cfg config.AISchedulingConfig,
	lg logger.Logger,
) *AISchedulingService {
	return &AISchedulingService{
		matchmaking: matchmaking,
		boxerStore:  boxerStore,
		fightStore:  fightStore,
		eventStore:  eventStore,
		db:          db,
		cfg:         cfg,
		lg:          lg,
	}
}

// Schedule books a single AI-vs-AI fight between boxerID and opponentID.
// It is atomic (one transaction), guarded (readiness re-check, then the pacing
// rules, then the double-booking guard — all under a per-boxer advisory lock),
// and idempotent (a repeat for the same pairing is a clean skip).
//
// On success it returns (fightID > 0, "", nil). An expected skip returns
// (0, reason, nil) with reason in {SkipNotReady, SkipMinGap,
// SkipMaxConcurrent, SkipCapReached, SkipAlreadyBooked}. A hard failure
// returns (0, "", err).
func (s *AISchedulingService) Schedule(ctx context.Context, boxerID, opponentID int, now domain.GameTime) (domain.FightID, string, error) {
	sub := domain.BoxerID(boxerID)
	opp := domain.BoxerID(opponentID)

	// 1. Cheap readiness re-check before opening a transaction.
	if ok, reason, err := s.pairedReady(ctx, sub, opp, now); !ok {
		if err != nil {
			return 0, "", err
		}
		return 0, reason, nil
	}

	// 2. Transaction at the default isolation level (READ COMMITTED). The
	//    per-boxer advisory lock below supplies the serialization; a fresh
	//    per-statement snapshot is exactly what the check-then-insert needs.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = tx.Rollback() }() // ignored after a successful Commit

	// 3. Per-boxer advisory locks in ascending id order (deadlock-free).
	lo, hi := sub, opp
	if hi < lo {
		lo, hi = hi, lo
	}
	if err := s.fightStore.AdvisoryLockTx(ctx, tx, int(lo)); err != nil {
		return 0, "", err
	}
	if err := s.fightStore.AdvisoryLockTx(ctx, tx, int(hi)); err != nil {
		return 0, "", err
	}

	// 4. Double-booking guard (idempotency): same pairing already booked?
	booked, err := s.fightStore.PairingScheduledTx(ctx, tx, sub, opp)
	if err != nil {
		return 0, "", err
	}
	if booked {
		return 0, SkipAlreadyBooked, nil
	}

	// 5. Pacing rules over freshly-read fight state.
	proposed := now.Add(time.Duration(s.cfg.FightLeadHours * float64(time.Hour))).AsTime()
	subState, err := s.fightStore.BoxerFightStateTx(ctx, tx, sub)
	if err != nil {
		return 0, "", err
	}
	oppState, err := s.fightStore.BoxerFightStateTx(ctx, tx, opp)
	if err != nil {
		return 0, "", err
	}
	total, err := s.fightStore.TotalScheduledTx(ctx, tx)
	if err != nil {
		return 0, "", err
	}
	if ok, reason := PacingDecision(PacingInput{
		MinGapDays:        s.cfg.MinGapDays,
		MaxConcurrent:     s.cfg.MaxConcurrent,
		MaxTotalScheduled: s.cfg.MaxTotalScheduled,
		ScheduledTime:     proposed,
		SubjectLastFight:  subState.LastFightTime,
		OpponentLastFight: oppState.LastFightTime,
		SubjectUpcoming:   subState.Upcoming,
		OpponentUpcoming:  oppState.Upcoming,
		TotalScheduled:    total,
	}); !ok {
		return 0, reason, nil
	}

	// 6. Book: the fight row and its competition event, atomically.
	fightID, err := s.fightStore.CreateTx(ctx, tx, sub, opp, proposed, 12)
	if err != nil {
		return 0, "", err
	}
	payload, _ := json.Marshal(map[string]int{
		"fight_id": int(fightID), "boxer1_id": int(sub), "boxer2_id": int(opp),
	})
	if err := s.eventStore.CreateTx(ctx, tx, &model.ScheduledEvent{
		BoxerID:   int(sub),
		EventType: model.EventTypeCompetition,
		EventTime: proposed,
		Processed: false,
		EventData: model.EventData(payload),
	}); err != nil {
		return 0, "", err
	}

	if err := tx.Commit(); err != nil {
		return 0, "", err
	}
	return fightID, "", nil
}

// pairedReady is the pre-transaction readiness re-check for a booking: both
// boxers must exist and pass the shared availability predicate (MAT-191) —
// retired, forced rest/recovery, upcoming fight, exhausted, unhealthy. A boxer
// that no longer exists is treated as not-ready (a clean skip, not a crash);
// any other DB error is a hard failure. It returns (ok, reason, err).
//
// Clock note (MAT-96 split): the predicate runs on game time for retired_at /
// forced_recovery_until; forced_rest_until keeps MAT-190's direct game-time
// comparison here (the column is wall-clock by design — matchmaking and
// booking gate it against wall now).
func (s *AISchedulingService) pairedReady(ctx context.Context, sub, opp domain.BoxerID, now domain.GameTime) (bool, string, error) {
	nowTime := now.AsTime()
	for _, id := range []domain.BoxerID{sub, opp} {
		b, err := s.boxerStore.GetByID(ctx, id)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return false, SkipNotReady, nil
			}
			return false, "", err
		}
		if b.ForcedRestUntil != nil && b.ForcedRestUntil.After(nowTime) {
			return false, SkipNotReady, nil
		}
		// Condition gating via the shared predicate (MAT-191): retired,
		// recovery, exhausted, unhealthy. Upcoming-fight is deliberately NOT
		// fed here — the pacing rules below own that verdict with their own
		// reasons (max_concurrent / min_gap), and MAT-190 tests pin it.
		ok, _ := availability.Check(availability.Input{
			RetiredAt:           b.RetiredAt,
			FatigueScore:        b.FatigueScore,
			Health:              b.Health,
			ForcedRecoveryUntil: b.ForcedRecoveryUntil,
			Now:                 nowTime,
		})
		if !ok {
			return false, SkipNotReady, nil
		}
	}
	return true, "", nil
}

// EnsureEvents is the autonomous AI fight-scheduling driver (MAT-190). It
// selects eligible AI boxers (bounded per tick), runs MAT-189's RunBatch for
// their opponent choices, and books each choice via Schedule. It is idempotent
// per game-time anchor: a boxer that already has a scheduled fight or a pending
// competition event is excluded from the eligible set, so a same-anchor re-run
// books zero. Returns the number of fights booked this tick.
func (s *AISchedulingService) EnsureEvents(ctx context.Context, now domain.GameTime) (int, error) {
	limit := s.cfg.BatchPerTick
	if limit <= 0 {
		limit = 20
	}
	ids, err := s.fightStore.EligibleAIBoxerIDs(ctx, limit)
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	outcomes, err := s.matchmaking.RunBatch(ctx, ids, now, 0)
	if err != nil {
		return 0, err
	}
	booked := 0
	for _, o := range outcomes {
		if o.OpponentID == 0 {
			if o.Reason != "" {
				s.lg.Debug("ai-scheduling: no selection", "boxer_id", o.BoxerID, "reason", o.Reason)
			}
			continue
		}
		fightID, reason, sErr := s.Schedule(ctx, o.BoxerID, o.OpponentID, now)
		switch {
		case sErr != nil:
			s.lg.Warn("ai-scheduling: booking failed", "boxer_id", o.BoxerID, "opponent_id", o.OpponentID, "error", sErr.Error())
		case int(fightID) > 0:
			booked++
		default:
			s.lg.Debug("ai-scheduling: skip", "boxer_id", o.BoxerID, "opponent_id", o.OpponentID, "reason", reason)
		}
	}
	return booked, nil
}

// GetCalendar returns the scheduled fights in [from, to], ordered by scheduled
// time ascending, capped by limit (the world fight calendar, MAT-190). It
// delegates to the index-backed store query.
func (s *AISchedulingService) GetCalendar(ctx context.Context, from, to time.Time, limit int) ([]*model.Fight, error) {
	return s.fightStore.GetScheduledInRange(ctx, from, to, limit)
}

// GetWorldCalendar returns the scheduled fights in [from, to] enriched with
// boxer names and a player-involved flag (MAT-196). Same ordering and cap as
// GetCalendar.
func (s *AISchedulingService) GetWorldCalendar(ctx context.Context, from, to time.Time, limit int) ([]*model.WorldCalendarFight, error) {
	return s.fightStore.GetWorldCalendar(ctx, from, to, limit)
}
