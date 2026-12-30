package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/lib/pq"
)

// ErrSetbackAlreadyRecorded is returned by InsertTx when a setback row for
// (boxer, fight) already exists - the UNIQUE(boxer_id, fight_id) constraint is
// the per-fight idempotency guard for MAT-198.
var ErrSetbackAlreadyRecorded = errors.New("store: setback already recorded for fight")

// SetbackStore persists the boxer_setbacks audit rows plus the two setback
// columns on boxers (avoidance window) and personas.peak_rank. All writes
// accept a caller-owned *sql.Tx so the service can commit them inside the same
// transaction as its decision log (MAT-179).
type SetbackStore struct {
	db *sql.DB
}

// NewSetbackStore constructs a SetbackStore over db.
func NewSetbackStore(db *sql.DB) *SetbackStore {
	return &SetbackStore{db: db}
}

// InsertTx records the setback audit row; returns ErrSetbackAlreadyRecorded on
// UNIQUE(boxer_id, fight_id) conflict.
func (s *SetbackStore) InsertTx(ctx context.Context, tx *sql.Tx, boxerID, fightID int, setbackType string, occurredAt time.Time) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO boxer_setbacks (boxer_id, fight_id, setback_type, occurred_at) VALUES ($1, $2, $3, $4)`,
		boxerID, fightID, setbackType, occurredAt)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: boxer %d fight %d", ErrSetbackAlreadyRecorded, boxerID, fightID)
		}
		return fmt.Errorf("inserting setback: %w", err)
	}
	return nil
}

// (boxer, fight) already exists - the UNIQUE(boxer_id, fight_id) constraint is
func (s *SetbackStore) ExistsForFight(ctx context.Context, boxerID, fightID int) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM boxer_setbacks WHERE boxer_id = $1 AND fight_id = $2)`,
		boxerID, fightID).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("checking setback existence: %w", err)
	}
	return exists, nil
}

// UpdatePeakRankTx sets personas.peak_rank = rank when rank > 0 and
// (peak_rank IS NULL OR rank < peak_rank). No-op otherwise (including when no
// persona row exists yet for the boxer). Returns rows affected.
func (s *SetbackStore) UpdatePeakRankTx(ctx context.Context, tx *sql.Tx, boxerID, rank int) (int64, error) {
	if rank <= 0 {
		return 0, nil
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE personas SET peak_rank = $2 WHERE boxer_id = $1 AND (peak_rank IS NULL OR $2 < peak_rank)`,
		boxerID, rank)
	if err != nil {
		return 0, fmt.Errorf("updating peak rank: %w", err)
	}
	return res.RowsAffected()
}

// SetAvoidanceTx sets setback_avoid_higher_ranked = true and
// setback_avoid_until = until on boxers.
func (s *SetbackStore) SetAvoidanceTx(ctx context.Context, tx *sql.Tx, boxerID int, until time.Time) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE boxers SET setback_avoid_higher_ranked = true, setback_avoid_until = $2 WHERE id = $1`,
		boxerID, until)
	if err != nil {
		return fmt.Errorf("setting avoidance: %w", err)
	}
	return nil
}

// ClearAvoidanceTx resets both columns to false/NULL.
func (s *SetbackStore) ClearAvoidanceTx(ctx context.Context, tx *sql.Tx, boxerID int) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE boxers SET setback_avoid_higher_ranked = false, setback_avoid_until = NULL WHERE id = $1`,
		boxerID)
	if err != nil {
		return fmt.Errorf("clearing avoidance: %w", err)
	}
	return nil
}

// GetAvoidance returns (active bool, until time.Time) honoring game-time
// expiry: active = column true AND until after now. The returned time is the
// stored deadline (zero when never set).
func (s *SetbackStore) GetAvoidance(ctx context.Context, boxerID int, now time.Time) (bool, time.Time, error) {
	var flag bool
	var until *time.Time
	err := s.db.QueryRowContext(ctx,
		`SELECT setback_avoid_higher_ranked, setback_avoid_until FROM boxers WHERE id = $1`,
		boxerID).Scan(&flag, &until)
	if err == sql.ErrNoRows {
		return false, time.Time{}, nil
	}
	if err != nil {
		return false, time.Time{}, fmt.Errorf("getting avoidance: %w", err)
	}
	if !flag || until == nil {
		return false, time.Time{}, nil
	}
	active := until.After(now)
	return active, *until, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pq.Error
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return true
	}
	return false
}
