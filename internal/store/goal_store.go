package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/model"
)

// ErrGoalAlreadyResolved is returned by ResolveTx when the goal is not in
// the active state (one-shot lifecycle: active -> achieved|abandoned).
var ErrGoalAlreadyResolved = errors.New("store: goal already resolved")

// ErrGoalNotFound is returned when no goal row exists for the given id.
var ErrGoalNotFound = errors.New("store: goal not found")

// GoalStore persists the goals table (MAT-184, AI career goals).
//
// All goal timestamps (created_at, updated_at, resolved_at) are GAME time,
// not wall clock: the world clock runs ahead of the wall clock, and the
// max-age window and API freshness filter are both measured in game time.
// Callers must pass the current game time (world clock) into Insert/InsertTx
// and ResolveTx — never time.Now().
type GoalStore struct {
	db *sql.DB
}

// NewGoalStore returns a store bound to db.
func NewGoalStore(db *sql.DB) *GoalStore {
	return &GoalStore{db: db}
}

func encodeParams(p map[string]any) ([]byte, error) {
	if p == nil {
		p = map[string]any{}
	}
	return json.Marshal(p)
}

// now must be the current GAME time (see the GoalStore doc); it stamps
// created_at and updated_at.
func (s *GoalStore) InsertTx(ctx context.Context, tx *sql.Tx, boxerID int, g model.Goal, now time.Time) (int, error) {
	if g.Status == "" {
		g.Status = model.GoalActive
	}
	params, err := encodeParams(g.Params)
	if err != nil {
		return 0, err
	}
	var id int
	err = tx.QueryRowContext(ctx, `
		INSERT INTO goals (boxer_id, type, params, priority, status, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		RETURNING id`,
		boxerID, g.Type, params, g.Priority, g.Status, now).
		Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Insert writes a goal in its own transaction, for standalone use. now must
// be the current GAME time (see the GoalStore doc).
func (s *GoalStore) Insert(ctx context.Context, boxerID int, g model.Goal, now time.Time) (int, error) {
	var id int
	err := domain.ExecInTransactionWithContext(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var insErr error
		id, insErr = s.InsertTx(ctx, tx, boxerID, g, now)
		return insErr
	}, nil)
	return id, err
}

// scanGoal maps one goals row onto model.Goal.
func scanGoal(row interface{ Scan(dest ...any) error }) (*model.Goal, error) {
	var g model.Goal
	var params []byte
	var status string
	err := row.Scan(&g.ID, &g.BoxerID, &g.Type, &params, &g.Priority, &status,
		&g.ResolvedAt, &g.ResolutionNote, &g.CreatedAt, &g.UpdatedAt)
	if err != nil {
		return nil, err
	}
	g.Status = model.GoalStatus(status)
	if err := json.Unmarshal(params, &g.Params); err != nil {
		return nil, err
	}
	if g.Params == nil {
		g.Params = map[string]any{}
	}
	return &g, nil
}

const goalColumns = `id, boxer_id, type, params, priority, status, resolved_at, resolution_note, created_at, updated_at`

// GetActive returns all active goals for a boxer, highest priority first.
func (s *GoalStore) GetActive(ctx context.Context, boxerID int) ([]model.Goal, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+goalColumns+` FROM goals
		WHERE boxer_id = $1 AND status = 'active'
		ORDER BY priority DESC, id ASC`, boxerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectGoals(rows)
}

// GetActiveFresh returns active goals created within maxAge of now
// (a goal is "fresh" while now - created_at <= maxAge). maxAge <= 0 means
// no freshness filter.
func (s *GoalStore) GetActiveFresh(ctx context.Context, boxerID int, now time.Time, maxAge time.Duration) ([]model.Goal, error) {
	query := `SELECT ` + goalColumns + ` FROM goals WHERE boxer_id = $1 AND status = 'active'`
	args := []any{boxerID}
	if maxAge > 0 {
		query += ` AND created_at >= $2`
		args = append(args, now.Add(-maxAge))
	}
	query += ` ORDER BY priority DESC, id ASC`
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return collectGoals(rows)
}

// GetByID returns one goal by primary key, or ErrGoalNotFound.
func (s *GoalStore) GetByID(ctx context.Context, id int) (*model.Goal, error) {
	g, err := scanGoal(s.db.QueryRowContext(ctx, `SELECT `+goalColumns+` FROM goals WHERE id = $1`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrGoalNotFound
		}
		return nil, err
	}
	return g, nil
}

// CountActive counts active goals for a boxer.
func (s *GoalStore) CountActive(ctx context.Context, boxerID int) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM goals WHERE boxer_id = $1 AND status = 'active'`, boxerID).Scan(&n)
	if err != nil {
		return 0, err
	}
	return n, nil
}

// HasAchievedGoalOfType reports whether the boxer has any goal of the given
// type in the achieved state. Used by the retirement engine (MAT-187): a
// achieved retirement goal is a dormant hook that retires the boxer on their
// next world-clock tick.
func (s *GoalStore) HasAchievedGoalOfType(ctx context.Context, boxerID int, goalType string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM goals WHERE boxer_id = $1 AND type = $2 AND status = 'achieved'`,
		boxerID, goalType).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// HasResolvedRankGoalBelow reports whether the boxer has at least one
// resolved (achieved|abandoned) rank_target whose target rank is strictly
// below the given current rank — i.e. a prior ambition goal "left behind" as
// they fell down the rankings (MAT-198 comeback bound, spec §4).
func (s *GoalStore) HasResolvedRankGoalBelow(ctx context.Context, boxerID int, currentRank int) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM goals
		WHERE boxer_id = $1 AND type = 'rank_target'
		  AND status IN ('achieved', 'abandoned')
		  AND (params->>'rank')::int > $2`,
		boxerID, currentRank).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// ResolveTx moves an active goal to a terminal status inside the caller's
// transaction. Resolving an already-resolved goal returns ErrGoalAlreadyResolved
// (one-shot lifecycle). An empty note is stored as NULL.
func (s *GoalStore) ResolveTx(ctx context.Context, tx *sql.Tx, id int, status model.GoalStatus, note string, resolvedAt time.Time) error {
	res, err := tx.ExecContext(ctx, `
		UPDATE goals
		SET status = $2, resolved_at = $3, resolution_note = NULLIF($4, ''), updated_at = $3
		WHERE id = $1 AND status = 'active'`,
		id, status, resolvedAt, note)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrGoalAlreadyResolved
	}
	return nil
}

func collectGoals(rows *sql.Rows) ([]model.Goal, error) {
	var goals []model.Goal
	for rows.Next() {
		g, err := scanGoal(rows)
		if err != nil {
			return nil, err
		}
		goals = append(goals, *g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return goals, nil
}
