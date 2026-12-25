-- +goose Up
-- SQL in this section is executed when the migration is applied.

-- MAT-187: AI boxer retirement. `boxers.retired_at` marks the game time an AI
-- boxer ended its career (NULL = active). Set once, never cleared in the
-- normal flow; reprocessing is guarded by it being non-NULL.
ALTER TABLE boxers
    ADD COLUMN IF NOT EXISTS retired_at TIMESTAMPTZ NULL;

CREATE INDEX IF NOT EXISTS idx_boxers_retired ON boxers(retired_at)
    WHERE retired_at IS NOT NULL;

COMMENT ON COLUMN boxers.retired_at IS
    'Game time the AI boxer retired (NULL = active). MAT-187.';

-- Extend the goals type set with 'retirement': the dormant career-termination
-- hook. When an AI boxer has an achieved goal of this type it retires (the
-- producer that writes such a goal is out of scope for MAT-187; the hook just
-- needs the type to be legal). The original constraint was an inline CHECK that
-- Postgres named goals_type_check; drop and re-add it with the extra value.
ALTER TABLE goals DROP CONSTRAINT IF EXISTS goals_type_check;
ALTER TABLE goals ADD CONSTRAINT goals_type_check CHECK (type IN (
    'rank_target','record_target','skill_target','rival_challenge',
    'win_streak_target','retirement'
));

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.

ALTER TABLE goals DROP CONSTRAINT IF EXISTS goals_type_check;
ALTER TABLE goals ADD CONSTRAINT goals_type_check CHECK (type IN (
    'rank_target','record_target','skill_target','rival_challenge',
    'win_streak_target'
));

DROP INDEX IF EXISTS idx_boxers_retired;
ALTER TABLE boxers DROP COLUMN IF EXISTS retired_at;
