package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/world"
)

// ErrInvalidWorldEvent is returned when an event's type or importance
// falls outside the closed taxonomy.
var ErrInvalidWorldEvent = errors.New("store: invalid world event type or importance")

// WorldEvent is one persisted row of the world event log (MAT-181,
// ADR-010 §6). ActorID/TargetID/FightID are 0 when NULL in the row.
type WorldEvent struct {
	ID         int64
	Type       world.EventType
	Importance world.Importance
	ActorID    int
	TargetID   int
	FightID    int
	Data       map[string]any
	OccurredAt time.Time
}

// WorldEventStore persists the append-only world_events log.
type WorldEventStore struct {
	db *sql.DB
}

// NewWorldEventStore returns a store bound to db.
func NewWorldEventStore(db *sql.DB) *WorldEventStore {
	return &WorldEventStore{db: db}
}

// InsertTx records an event inside the caller's transaction so it commits
// or rolls back with the triggering effect (MAT-181: no event without
// effect, no effect without event). It returns the new row id.
func (s *WorldEventStore) InsertTx(ctx context.Context, tx *sql.Tx, e world.Event) (int64, error) {
	if !e.Type.Valid() || !e.Importance.Valid() {
		return 0, fmt.Errorf("%w: type=%q importance=%d", ErrInvalidWorldEvent, e.Type, e.Importance)
	}

	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO world_events (type, importance, actor_boxer_id, target_boxer_id, fight_id, data, occurred_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7)
		RETURNING id`,
		string(e.Type),
		int(e.Importance),
		nullIfZero(e.ActorID),
		nullIfZero(e.TargetID),
		nullIfZero(e.FightID),
		orEmptyAny(e.Data),
		e.OccurredAt,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Insert records an event in its own transaction, for standalone use.
func (s *WorldEventStore) Insert(ctx context.Context, e world.Event) (int64, error) {
	var id int64
	err := domain.ExecInTransactionWithContext(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var insertErr error
		id, insertErr = s.InsertTx(ctx, tx, e)
		return insertErr
	}, nil)
	return id, err
}

// WorldEventFilter narrows the feed query; zero values are ignored.
// BoxerID matches COALESCE(actor_boxer_id, target_boxer_id) — i.e. the actor
// when set, else the target. It does NOT match rows where the boxer is only
// the target of an event with a non-null actor (MAT-206 review note).
type WorldEventFilter struct {
	BoxerID       int
	Type          world.EventType
	MinImportance world.Importance
}

// List returns world events, newest first (occurred_at desc, id desc as a
// stable tiebreaker — both covered by idx_we_occurred_at), with optional
// filters. limit/offset bound the page.
func (s *WorldEventStore) List(ctx context.Context, f WorldEventFilter, limit, offset int) ([]WorldEvent, error) {
	where := []string{}
	args := []any{}
	add := func(sql string, arg any) {
		args = append(args, arg)
		where = append(where, fmt.Sprintf(sql, len(args)))
	}
	if f.BoxerID > 0 {
		add(`(COALESCE(actor_boxer_id, target_boxer_id) = $%d)`, f.BoxerID)
	}
	if f.Type != "" {
		add(`type = $%d`, string(f.Type))
	}
	if f.MinImportance > 0 {
		add(`importance >= $%d`, int(f.MinImportance))
	}
	if limit <= 0 {
		limit = 100
	}

	query := `SELECT id, type, importance, actor_boxer_id, target_boxer_id, fight_id, data, occurred_at
		FROM world_events`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY occurred_at DESC, id DESC LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]WorldEvent, 0)
	for rows.Next() {
		var e WorldEvent
		var (
			actorID, targetID, fightID sql.NullInt64
			data                       []byte
		)
		if err := rows.Scan(&e.ID, &e.Type, &e.Importance, &actorID, &targetID, &fightID, &data, &e.OccurredAt); err != nil {
			return nil, err
		}
		if actorID.Valid {
			e.ActorID = int(actorID.Int64)
		}
		if targetID.Valid {
			e.TargetID = int(targetID.Int64)
		}
		if fightID.Valid {
			e.FightID = int(fightID.Int64)
		}
		e.Data = map[string]any{}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &e.Data); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListForBoxerInvolving returns the newest world events where boxerID is the
// actor OR the target (MAT-206). The generic filter's COALESCE predicate only
// matches the actor when set, which hides rows like rivalries (actor=lo,
// target=hi) from the non-actor member; this OR predicate covers both sides.
// The query rides idx_we_actor_time / idx_we_target_time (migration 00030).
func (s *WorldEventStore) ListForBoxerInvolving(ctx context.Context, boxerID int, limit int) ([]WorldEvent, error) {
	if limit <= 0 {
		limit = 100
	}
	query := `SELECT id, type, importance, actor_boxer_id, target_boxer_id, fight_id, data, occurred_at
		FROM world_events
		WHERE actor_boxer_id = $1 OR target_boxer_id = $1
		ORDER BY occurred_at DESC, id DESC LIMIT $2`

	rows, err := s.db.QueryContext(ctx, query, boxerID, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]WorldEvent, 0)
	for rows.Next() {
		var e WorldEvent
		var (
			actorID, targetID, fightID sql.NullInt64
			data                       []byte
		)
		if err := rows.Scan(&e.ID, &e.Type, &e.Importance, &actorID, &targetID, &fightID, &data, &e.OccurredAt); err != nil {
			return nil, err
		}
		if actorID.Valid {
			e.ActorID = int(actorID.Int64)
		}
		if targetID.Valid {
			e.TargetID = int(targetID.Int64)
		}
		if fightID.Valid {
			e.FightID = int(fightID.Int64)
		}
		e.Data = map[string]any{}
		if len(data) > 0 {
			if err := json.Unmarshal(data, &e.Data); err != nil {
				return nil, err
			}
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// CountEventsSince returns per-type counts of world events with
// occurred_at >= since (MAT-203 world pulse). The window predicate rides the
// idx_we_occurred_at index; GROUP BY bounds the result to the closed event
// taxonomy (≤ 8 rows), so no LIMIT is needed. Types with zero events are
// absent from the map.
func (s *WorldEventStore) CountEventsSince(ctx context.Context, since time.Time) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT type, COUNT(*)
		FROM world_events
		WHERE occurred_at >= $1
		GROUP BY type`, since)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	counts := make(map[string]int)
	for rows.Next() {
		var eventType string
		var count int
		if err := rows.Scan(&eventType, &count); err != nil {
			return nil, err
		}
		counts[eventType] = count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return counts, nil
}

// nullIfZero maps 0 to NULL so zero values mean "not present".
func nullIfZero(v int) any {
	if v == 0 {
		return nil
	}
	return v
}
