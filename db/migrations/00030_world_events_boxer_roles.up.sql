-- +goose Up
-- MAT-206 review fix: career timelines fetch a boxer's events where they are
-- actor OR target (rivalry rows carry actor=lo/target=hi, so the COALESCE
-- index alone hides them from the non-actor member). One index per role column
-- lets Postgres bitmap-OR the two lookups.

CREATE INDEX idx_we_actor_time  ON world_events (actor_boxer_id,  occurred_at DESC);
CREATE INDEX idx_we_target_time ON world_events (target_boxer_id, occurred_at DESC);

-- +goose Down
DROP INDEX IF EXISTS idx_we_target_time;
DROP INDEX IF EXISTS idx_we_actor_time;