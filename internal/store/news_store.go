package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mormm/boxing/internal/domain"
	"github.com/mormm/boxing/internal/world"
)

// ErrInvalidNews is returned when a news row's importance falls outside the
// world-event importance scale.
var ErrInvalidNews = errors.New("store: invalid news importance")

// News is one persisted row of the news table (MAT-192, ADR-010 §7): the
// deterministic headline for a world event. WorldEventID is UNIQUE — one
// row per event is the idempotency backstop.
type News struct {
	ID           int64
	WorldEventID int64
	Headline     string
	Body         string
	Importance   world.Importance
	PublishedAt  time.Time
}

// NewsStore persists the news table.
type NewsStore struct {
	db *sql.DB
}

// NewNewsStore returns a store bound to db.
func NewNewsStore(db *sql.DB) *NewsStore {
	return &NewsStore{db: db}
}

// InsertTx records a news row inside the caller's transaction so it commits
// or rolls back with the event that produced it. It returns the new row id.
func (s *NewsStore) InsertTx(ctx context.Context, tx *sql.Tx, n News) (int64, error) {
	if !n.Importance.Valid() {
		return 0, fmt.Errorf("%w: importance=%d", ErrInvalidNews, int(n.Importance))
	}

	var id int64
	err := tx.QueryRowContext(ctx, `
		INSERT INTO news (world_event_id, headline, body, importance, published_at)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING id`,
		n.WorldEventID,
		n.Headline,
		n.Body,
		int(n.Importance),
		n.PublishedAt,
	).Scan(&id)
	if err != nil {
		return 0, err
	}
	return id, nil
}

// Insert records a news row in its own transaction, for standalone use.
func (s *NewsStore) Insert(ctx context.Context, n News) (int64, error) {
	var id int64
	err := domain.ExecInTransactionWithContext(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var insertErr error
		id, insertErr = s.InsertTx(ctx, tx, n)
		return insertErr
	}, nil)
	return id, err
}

// List returns news rows, newest first (published_at DESC, id DESC as a
// stable tiebreaker — covered by idx_news_published). limit/offset bound
// the page.
func (s *NewsStore) List(ctx context.Context, limit, offset int) ([]News, error) {
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, world_event_id, headline, body, importance, published_at
		FROM news
		ORDER BY published_at DESC, id DESC
		LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]News, 0)
	for rows.Next() {
		var n News
		if err := rows.Scan(&n.ID, &n.WorldEventID, &n.Headline, &n.Body, &n.Importance, &n.PublishedAt); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
