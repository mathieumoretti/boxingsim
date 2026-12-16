-- +goose Up
-- SQL in this section is executed when the migration is applied.

-- MAT-184: AI career goals (adr/010-ai-career-domain-model.md §4 + §6, type
-- set extended to five; win_streak_target owner-approved beyond the ADR's four).
-- Present only for AI boxers; lifecycle is one-shot: active -> achieved|abandoned.

CREATE TABLE goals (
    id          SERIAL PRIMARY KEY,
    boxer_id    INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    type        TEXT NOT NULL CHECK (type IN ('rank_target','record_target','skill_target',
                                              'rival_challenge','win_streak_target')),
    params      JSONB NOT NULL DEFAULT '{}',
    priority    REAL NOT NULL DEFAULT 1.0,
    status      TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','achieved','abandoned')),
    resolved_at TIMESTAMPTZ,
    resolution_note TEXT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_goals_boxer_status ON goals(boxer_id, status);
CREATE INDEX idx_goals_type ON goals(type) WHERE status = 'active';

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.

DROP INDEX IF EXISTS idx_goals_type;
DROP INDEX IF EXISTS idx_goals_boxer_status;
DROP TABLE IF EXISTS goals;
