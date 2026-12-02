-- +goose Up
-- SQL in this section is executed when the migration is applied.

-- MAT-179: Simulation versioning and AI decision logging
-- Append-only log of AI decisions; one row per decision, written in the same
-- transaction as the decision's effect (see docs/ai-decision-logging-contract.md).

CREATE TABLE ai_decisions (
    id                    BIGSERIAL PRIMARY KEY,
    boxer_id              INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    decided_at_game_time  TIMESTAMPTZ NOT NULL,
    subsystem             TEXT NOT NULL,
    engine_version        TEXT NOT NULL,
    seed                  BIGINT NOT NULL,
    action                TEXT NOT NULL,
    utilities             JSONB NOT NULL DEFAULT '{}',
    inputs                JSONB NOT NULL DEFAULT '{}',
    created_at            TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE ai_decisions ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring','matchmaking'));

CREATE INDEX idx_ai_decisions_boxer_time ON ai_decisions (boxer_id, decided_at_game_time DESC);
CREATE INDEX idx_ai_decisions_subsystem  ON ai_decisions (subsystem, engine_version);

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.

DROP INDEX IF EXISTS idx_ai_decisions_subsystem;
DROP INDEX IF EXISTS idx_ai_decisions_boxer_time;
DROP TABLE IF EXISTS ai_decisions;
