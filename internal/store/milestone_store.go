package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrMilestoneAlreadyRecorded is returned by InsertTx when a milestone row for
// (boxer, kind) already exists - the UNIQUE(boxer_id, kind) constraint is the
// per-kind idempotency guard for MAT-199.
var ErrMilestoneAlreadyRecorded = errors.New("store: milestone already recorded")

// MilestoneStore persists the boxer_milestones audit rows (MAT-199). Writes
// accept a caller-owned *sql.Tx so the service can commit them inside the same
// transaction as its decision log (MAT-179), mirroring SetbackStore.
type MilestoneStore struct {
	db *sql.DB
}

// NewMilestoneStore constructs a MilestoneStore over db.
func NewMilestoneStore(db *sql.DB) *MilestoneStore {
	return &MilestoneStore{db: db}
}

// InsertTx records one milestone row; returns ErrMilestoneAlreadyRecorded on
// UNIQUE(boxer_id, kind) conflict. fightID 0 stores NULL (no fight anchor).
func (s *MilestoneStore) InsertTx(ctx context.Context, tx *sql.Tx, boxerID int, kind string, streak int, fightID int, occurredAt time.Time) error {
	var fid any
	if fightID > 0 {
		fid = fightID
	}
	_, err := tx.ExecContext(ctx,
		`INSERT INTO boxer_milestones (boxer_id, kind, streak, fight_id, occurred_at) VALUES ($1, $2, $3, $4, $5)`,
		boxerID, kind, streak, fid, occurredAt)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: boxer %d kind %s", ErrMilestoneAlreadyRecorded, boxerID, kind)
		}
		return fmt.Errorf("inserting milestone: %w", err)
	}
	return nil
}

// HasKind reports whether the boxer already has a recorded milestone of this
// kind.
func (s *MilestoneStore) HasKind(ctx context.Context, boxerID int, kind string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM boxer_milestones WHERE boxer_id = $1 AND kind = $2)`,
		boxerID, kind).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("checking milestone existence: %w", err)
	}
	return exists, nil
}
