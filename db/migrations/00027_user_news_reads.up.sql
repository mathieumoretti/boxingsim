-- +goose Up
-- MAT-203: per-player news read state for the unread indicator.
-- Design choice (documented in docs/superpowers/plans/2026-12-30-mat-203):
-- an additive single-purpose table, NOT a generic player_prefs table — one
-- preference exists today; YAGNI until a second one appears. last_seen_news
-- stores GAME time (same clock as news.published_at) so "new since last
-- visit" comparisons are consistent even when the world clock is paused.

CREATE TABLE user_news_reads (
    user_id        INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    last_seen_news TIMESTAMPTZ NOT NULL
);

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.
-- Reverse of Up: drop the table (its FK to users disappears with it).

DROP TABLE IF EXISTS user_news_reads;