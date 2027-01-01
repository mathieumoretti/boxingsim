package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrRivalryExists is returned by InsertTx when the pair already has a row —
// the canonical-order UNIQUE(boxer_a, boxer_b) constraint is the duplicate-pair
// guard for MAT-205.
var ErrRivalryExists = errors.New("store: rivalry already exists")

// ErrRivalryNotFound is returned by GetPairTx/GetPair when no row exists for
// the pair (any state).
var ErrRivalryNotFound = errors.New("store: rivalry not found")

// RivalryState values for boxer_rivalries.state.
const (
	RivalryStateActive  = "active"
	RivalryStateExpired = "expired"
)

// Rivalry is one persisted rivalry between two AI boxers, stored with the
// canonical ordering boxer_a < boxer_b (MAT-205).
type Rivalry struct {
	ID            int
	BoxerA        int
	BoxerB        int
	Intensity     int
	State         string
	CreatedGameAt time.Time
	UpdatedGameAt time.Time
	RematchCount  int
}

// RivalryStore persists boxer_rivalries rows (MAT-205). Writes accept a
// caller-owned *sql.Tx so the service can commit them inside the same
// transaction as its decision log (MAT-179), mirroring MilestoneStore.
type RivalryStore struct {
	db *sql.DB
}

// NewRivalryStore constructs a RivalryStore over db.
func NewRivalryStore(db *sql.DB) *RivalryStore {
	return &RivalryStore{db: db}
}

// canonicalPair sorts two boxer ids into (a, b) with a < b so the UNIQUE
// constraint guards the pair regardless of argument order.
func canonicalPair(x, y int) (int, int) {
	if x < y {
		return x, y
	}
	return y, x
}

// InsertTx records one rivalry row; returns ErrRivalryExists on pair
// conflict. occurredAt is game time and seeds both timestamps.
func (s *RivalryStore) InsertTx(ctx context.Context, tx *sql.Tx, a, b, intensity int, occurredAt time.Time) error {
	ca, cb := canonicalPair(a, b)
	_, err := tx.ExecContext(ctx,
		`INSERT INTO boxer_rivalries (boxer_a, boxer_b, intensity, state, created_game_at, updated_game_at)
		 VALUES ($1, $2, $3, $4, $5, $5)`,
		ca, cb, intensity, RivalryStateActive, occurredAt)
	if err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: pair (%d,%d)", ErrRivalryExists, ca, cb)
		}
		return fmt.Errorf("inserting rivalry: %w", err)
	}
	return nil
}

// GetPairTx fetches the rivalry row for a pair (any state), canonicalizing
// argument order; ErrRivalryNotFound when absent.
func (s *RivalryStore) GetPairTx(ctx context.Context, tx *sql.Tx, a, b int) (*Rivalry, error) {
	ca, cb := canonicalPair(a, b)
	return s.getPair(ctx, tx, ca, cb)
}

// GetPair is the non-transactional GetPairTx.
func (s *RivalryStore) GetPair(ctx context.Context, a, b int) (*Rivalry, error) {
	ca, cb := canonicalPair(a, b)
	return s.getPair(ctx, s.db, ca, cb)
}

func (s *RivalryStore) getPair(ctx context.Context, q sqlQueryer, a, b int) (*Rivalry, error) {
	r := &Rivalry{}
	err := q.QueryRowContext(ctx,
		`SELECT id, boxer_a, boxer_b, intensity, state, created_game_at, updated_game_at, rematch_count
		 FROM boxer_rivalries WHERE boxer_a = $1 AND boxer_b = $2`,
		a, b).Scan(&r.ID, &r.BoxerA, &r.BoxerB, &r.Intensity, &r.State,
		&r.CreatedGameAt, &r.UpdatedGameAt, &r.RematchCount)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: pair (%d,%d)", ErrRivalryNotFound, a, b)
		}
		return nil, fmt.Errorf("fetching rivalry: %w", err)
	}
	return r, nil
}

// sqlQueryer is the read interface shared by *sql.DB and *sql.Tx.
type sqlQueryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// UpdateTx applies an intensity/state/rematch-count change to a rivalry row;
// occurredAt becomes updated_game_at (game time).
func (s *RivalryStore) UpdateTx(ctx context.Context, tx *sql.Tx, id, intensity, rematchCount int, state string, occurredAt time.Time) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE boxer_rivalries SET intensity = $2, rematch_count = $3, state = $4, updated_game_at = $5 WHERE id = $1`,
		id, intensity, rematchCount, state, occurredAt)
	if err != nil {
		return fmt.Errorf("updating rivalry %d: %w", id, err)
	}
	return nil
}

// ListActiveForBoxer returns the boxer's active rivalries (both column
// directions), oldest first. Name resolution is the caller's job.
func (s *RivalryStore) ListActiveForBoxer(ctx context.Context, boxerID int) ([]Rivalry, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, boxer_a, boxer_b, intensity, state, created_game_at, updated_game_at, rematch_count
		 FROM boxer_rivalries
		 WHERE state = $1 AND (boxer_a = $2 OR boxer_b = $2)
		 ORDER BY created_game_at ASC`,
		RivalryStateActive, boxerID)
	if err != nil {
		return nil, fmt.Errorf("listing active rivalries for boxer %d: %w", boxerID, err)
	}
	defer rows.Close() //nolint:errcheck

	out := []Rivalry{}
	for rows.Next() {
		var r Rivalry
		if err := rows.Scan(&r.ID, &r.BoxerA, &r.BoxerB, &r.Intensity, &r.State,
			&r.CreatedGameAt, &r.UpdatedGameAt, &r.RematchCount); err != nil {
			return nil, fmt.Errorf("scanning rivalry: %w", err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating rivalries: %w", err)
	}
	return out, nil
}
