-- +goose Up
-- MAT-198: Setbacks and comebacks. Adds the transient effect state on boxers
-- (temporary high-risk-opponent avoidance), the historical peak rank on
-- personas (comeback bound input), the per-fight setback audit table whose
-- UNIQUE(boxer_id, fight_id) constraint is the idempotency guard, and widens
-- the world_events type taxonomy with 'goal_setback_comeback'.
--
-- Backfill note: existing personas deliberately get peak_rank = NULL. An
-- unknown peak conservatively disables the comeback bound check (spec §4);
-- no backfill query is run.

ALTER TABLE boxers
    ADD COLUMN setback_avoid_until TIMESTAMPTZ,
    ADD COLUMN setback_avoid_higher_ranked BOOLEAN NOT NULL DEFAULT false;

ALTER TABLE personas
    ADD COLUMN peak_rank INTEGER;

CREATE TABLE boxer_setbacks (
    id           SERIAL PRIMARY KEY,
    boxer_id     INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    fight_id     INTEGER NOT NULL,
    setback_type TEXT NOT NULL CHECK (setback_type IN ('upset', 'first_loss', 'streak_broken')),
    occurred_at  TIMESTAMPTZ NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (boxer_id, fight_id)
);

CREATE INDEX idx_boxer_setbacks_boxer ON boxer_setbacks(boxer_id);

-- Widen the world_events closed taxonomy (ADR-010 §7) with the comeback event;
-- Postgres cannot add a CHECK value in place, so drop and re-add (00024 pattern).
ALTER TABLE world_events DROP CONSTRAINT we_type_check;
ALTER TABLE world_events
    ADD CONSTRAINT we_type_check CHECK (type IN (
        'fight_result', 'upset', 'rank_movement', 'retirement',
        'goal_achieved', 'rivalry_formed', 'rivalry_escalated',
        'goal_setback_comeback'
    ));

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.

ALTER TABLE world_events DROP CONSTRAINT we_type_check;
ALTER TABLE world_events
    ADD CONSTRAINT we_type_check CHECK (type IN (
        'fight_result', 'upset', 'rank_movement', 'retirement',
        'goal_achieved', 'rivalry_formed', 'rivalry_escalated'
    ));

DROP INDEX IF EXISTS idx_boxer_setbacks_boxer;
DROP TABLE IF EXISTS boxer_setbacks;

ALTER TABLE personas DROP COLUMN IF EXISTS peak_rank;

ALTER TABLE boxers
    DROP COLUMN IF EXISTS setback_avoid_higher_ranked,
    DROP COLUMN IF EXISTS setback_avoid_until;