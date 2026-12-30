package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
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

// NewsFilter narrows a news query (MAT-195). Zero values mean "no filter".
type NewsFilter struct {
	// BoxerID > 0 matches news whose event has the boxer as actor OR target.
	BoxerID int
	// Importance > 0 matches news of exactly that importance level.
	Importance world.Importance
	// Since is a non-zero game time; only news published strictly after it
	// is returned (poller resume).
	Since time.Time
}

// NewsItem is one news row joined with its source world event's facts, so the
// API layer needs no second query for event type, boxer ids, or fight id.
type NewsItem struct {
	News
	EventType world.EventType
	ActorID   int // 0 = the event did not involve an actor
	TargetID  int // 0 = the event did not involve a target
	FightID   int // 0 = the event is not tied to a fight
}

// ListFiltered returns news rows joined with their world events, newest first
// (published_at DESC, id DESC tiebreaker), applying the filter's optional
// constraints. limit/offset bound the page; limit <= 0 falls back to 100.
func (s *NewsStore) ListFiltered(ctx context.Context, f NewsFilter, limit, offset int) ([]NewsItem, error) {
	where := []string{}
	args := []any{}
	add := func(sql string, arg any) {
		args = append(args, arg)
		where = append(where, fmt.Sprintf(sql, len(args)))
	}
	if f.BoxerID > 0 {
		// One placeholder referenced by both comparisons — append directly
		// since the add() closure emits only one index per format.
		args = append(args, f.BoxerID)
		where = append(where, fmt.Sprintf(`(we.actor_boxer_id = $%d OR we.target_boxer_id = $%d)`, len(args), len(args)))
	}
	if f.Importance > 0 {
		add(`n.importance = $%d`, int(f.Importance))
	}
	if !f.Since.IsZero() {
		add(`n.published_at > $%d`, f.Since)
	}
	if limit <= 0 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	query := `SELECT n.id, n.world_event_id, n.headline, n.body, n.importance, n.published_at,
		we.type, we.actor_boxer_id, we.target_boxer_id, we.fight_id
		FROM news n
		JOIN world_events we ON we.id = n.world_event_id`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += fmt.Sprintf(" ORDER BY n.published_at DESC, n.id DESC LIMIT $%d OFFSET $%d", len(args)+1, len(args)+2)
	args = append(args, limit, offset)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]NewsItem, 0)
	for rows.Next() {
		var item NewsItem
		var eventEventType string
		var actorID, targetID, fightID sql.NullInt64
		if err := rows.Scan(
			&item.ID, &item.WorldEventID, &item.Headline, &item.Body,
			&item.Importance, &item.PublishedAt,
			&eventEventType, &actorID, &targetID, &fightID,
		); err != nil {
			return nil, err
		}
		item.EventType = world.EventType(eventEventType)
		if actorID.Valid {
			item.ActorID = int(actorID.Int64)
		}
		if targetID.Valid {
			item.TargetID = int(targetID.Int64)
		}
		if fightID.Valid {
			item.FightID = int(fightID.Int64)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// MarkNewsRead records (or updates) the per-player "news seen" timestamp
// (MAT-203). seenAt is GAME time — the same clock as news.published_at — so
// unread comparisons stay consistent when the world clock is paused. The upsert
// keys on user_id, which is the table's primary key.
func (s *NewsStore) MarkNewsRead(ctx context.Context, userID int, seenAt time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_news_reads (user_id, last_seen_news)
		VALUES ($1, $2)
		ON CONFLICT (user_id) DO UPDATE SET last_seen_news = EXCLUDED.last_seen_news`,
		userID, seenAt)
	return err
}

// GetLastSeenNews returns the player's last-seen game-time timestamp. The
// second return is false when the player has never marked news read (no row).
func (s *NewsStore) GetLastSeenNews(ctx context.Context, userID int) (time.Time, bool, error) {
	var seenAt time.Time
	err := s.db.QueryRowContext(ctx,
		`SELECT last_seen_news FROM user_news_reads WHERE user_id = $1`, userID).Scan(&seenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	return seenAt, true, nil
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
