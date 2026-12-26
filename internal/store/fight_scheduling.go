package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// BoxerFightState holds the pacing-relevant fight facts for one boxer (MAT-190).
type BoxerFightState struct {
	// LastFightTime is the most recent fight that has actually started
	// (completed or in_progress) — the min-gap input. A future *scheduled*
	// fight is not a "last fight"; it is an upcoming fight (see Upcoming).
	LastFightTime time.Time
	// Upcoming is the scheduled/in_progress fight count — the max-concurrent input.
	Upcoming int
}

// CreateTx inserts a new fight inside the caller's transaction and returns the
// generated ID. It mirrors Create for use inside a multi-statement transaction
// (the MAT-190 AI booking primitive).
func (s *FightStore) CreateTx(ctx context.Context, tx *sql.Tx, boxer1ID, boxer2ID domain.BoxerID, scheduledTime time.Time, round int) (domain.FightID, error) {
	if err := validateBoxerIDForFight(boxer1ID); err != nil {
		return 0, err
	}
	if err := validateBoxerIDForFight(boxer2ID); err != nil {
		return 0, err
	}

	query := `
		INSERT INTO fights (boxer1_id, boxer2_id, scheduled_time, round)
		VALUES ($1, $2, $3, $4)
		RETURNING id`

	var id int
	err := tx.QueryRowContext(ctx, query, int(boxer1ID), int(boxer2ID), scheduledTime, round).Scan(&id)
	if err != nil {
		return 0, err
	}
	return domain.FightID(id), nil
}

// BoxerFightStateTx reads one boxer's pacing facts inside the caller's
// transaction: the most recent non-cancelled fight time (zero if none) and the
// count of scheduled/in_progress fights.
func (s *FightStore) BoxerFightStateTx(ctx context.Context, tx *sql.Tx, boxerID domain.BoxerID) (BoxerFightState, error) {
	if err := validateBoxerIDForFight(boxerID); err != nil {
		return BoxerFightState{}, err
	}

	query := `
		SELECT
			COALESCE(MAX(scheduled_time) FILTER (WHERE status IN ('completed', 'in_progress')), NULL),
			COUNT(*) FILTER (WHERE status IN ('scheduled', 'in_progress'))
		FROM fights
		WHERE boxer1_id = $1 OR boxer2_id = $1`

	var last sql.NullTime
	var upcoming int
	err := tx.QueryRowContext(ctx, query, int(boxerID)).Scan(&last, &upcoming)
	if err != nil {
		return BoxerFightState{}, err
	}

	state := BoxerFightState{Upcoming: upcoming}
	if last.Valid {
		state.LastFightTime = last.Time
	}
	return state, nil
}

// TotalScheduledTx returns the world-wide count of scheduled fights inside the
// caller's transaction (the pacing cap input).
func (s *FightStore) TotalScheduledTx(ctx context.Context, tx *sql.Tx) (int, error) {
	var total int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM fights WHERE status = 'scheduled'`).Scan(&total)
	return total, err
}

// PairingScheduledTx reports whether a non-cancelled scheduled/in_progress
// fight already exists between the two boxers, inside the caller's
// transaction (the idempotency / double-booking guard).
func (s *FightStore) PairingScheduledTx(ctx context.Context, tx *sql.Tx, a, b domain.BoxerID) (bool, error) {
	if err := validateBoxerIDForFight(a); err != nil {
		return false, err
	}
	if err := validateBoxerIDForFight(b); err != nil {
		return false, err
	}

	query := `
		SELECT COUNT(*) > 0
		FROM fights
		WHERE status IN ('scheduled', 'in_progress')
		  AND ((boxer1_id = $1 AND boxer2_id = $2) OR (boxer1_id = $2 AND boxer2_id = $1))`

	var found bool
	err := tx.QueryRowContext(ctx, query, int(a), int(b)).Scan(&found)
	return found, err
}

// AdvisoryLockTx takes a transaction-scoped advisory lock keyed on a boxer id,
// serializing per-boxer scheduling decisions (MAT-190). The lock is released
// when the transaction ends. Callers MUST lock in ascending boxer-id order to
// stay deadlock-free; the key namespace is 9019 (reserved for AI fight
// scheduling).
func (s *FightStore) AdvisoryLockTx(ctx context.Context, tx *sql.Tx, boxerID int) error {
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(9019, $1)`, boxerID)
	return err
}

// EligibleAIBoxerIDs returns the ids of AI boxers that can be considered for a
// new fight this tick (MAT-190): they have a persona, are not retired, have no
// pending/processing competition event, and have no scheduled/in_progress
// fight. Ordered by id (deterministic) and capped by limit. The
// not-exists filters are what make the autonomous driver idempotent per anchor.
func (s *FightStore) EligibleAIBoxerIDs(ctx context.Context, limit int) ([]int, error) {
	if limit <= 0 {
		limit = 20
	}

	query := `
		SELECT b.id
		FROM boxers b
		JOIN personas p ON p.boxer_id = b.id
		WHERE b.retired_at IS NULL
		AND NOT EXISTS (
			SELECT 1 FROM scheduled_events e
			WHERE e.boxer_id = b.id
			  AND e.event_type = 'competition'
			  AND e.status IN ('pending', 'processing'))
		AND NOT EXISTS (
			SELECT 1 FROM fights f
			WHERE (f.boxer1_id = b.id OR f.boxer2_id = b.id)
			  AND f.status IN ('scheduled', 'in_progress'))
		ORDER BY b.id
		LIMIT $1`

	rows, err := s.db.QueryContext(ctx, query, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	ids := make([]int, 0, limit)
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return ids, nil
}

// GetScheduledInRange returns scheduled fights whose scheduled_time falls in
// [from, to], ordered by scheduled_time ascending and capped by limit (the
// world fight calendar query, MAT-190). Uses the scheduled_time index.
func (s *FightStore) GetScheduledInRange(ctx context.Context, from, to time.Time, limit int) ([]*model.Fight, error) {
	if limit <= 0 {
		limit = 200
	}

	query := `
		SELECT id, boxer1_id, boxer2_id, status, scheduled_time, start_time, end_time,
		       winner_id, round, simulation_version, data, created_at, updated_at
		FROM fights
		WHERE status = 'scheduled'
		  AND scheduled_time >= $1
		  AND scheduled_time <= $2
		ORDER BY scheduled_time ASC
		LIMIT $3`

	rows, err := s.db.QueryContext(ctx, query, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	fights, err := s.scanFightsWithVersion(rows)
	if err != nil {
		return nil, err
	}
	if fights == nil {
		return []*model.Fight{}, nil // an empty window is an empty list, not nil
	}
	return fights, nil
}
