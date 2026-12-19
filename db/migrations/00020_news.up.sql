-- +goose Up
-- MAT-192: news — one deterministic news row per world event.
-- DDL verbatim ADR-010 §7 (approved); world_event_id UNIQUE enforces one
-- row per event (the idempotency backstop).
-- Note: up-only migration, matching repo convention (00001-00019).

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
