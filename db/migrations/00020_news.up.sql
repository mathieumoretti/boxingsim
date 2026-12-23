-- +goose Up
-- MAT-192: news — one deterministic news row per world event.
-- DDL verbatim ADR-010 §7 (approved); world_event_id UNIQUE enforces one
-- row per event (the idempotency backstop).
-- Down reverses Up: drops the index, then the news table.

CREATE TABLE news (
    id             BIGSERIAL PRIMARY KEY,
    world_event_id BIGINT NOT NULL UNIQUE REFERENCES world_events(id) ON DELETE CASCADE,
    headline       TEXT NOT NULL,
    body           TEXT NOT NULL,
    importance     SMALLINT NOT NULL CHECK (importance BETWEEN 1 AND 3),
    published_at   TIMESTAMPTZ NOT NULL,   -- game time
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_news_published ON news(published_at DESC);

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.
-- Reverse of Up: drop the index, then the table. The world_event_id FK is
-- owned by news, so it disappears with the table (world_events itself is
-- created by an earlier migration and is untouched).

DROP INDEX idx_news_published;
DROP TABLE news;
