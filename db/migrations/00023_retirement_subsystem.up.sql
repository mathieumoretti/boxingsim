-- +goose Up
-- MAT-187: AI retirement — admit the new "retirement" subsystem into the
-- ai_decisions CHECK constraint so retirement decisions can be logged.
-- The constraint is dropped and re-added with the widened value set (Postgres
-- cannot add values to an existing CHECK in place); Down restores the original
-- six-value set.

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement'));

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.
-- Restore the six-value subsystem set (pre-MAT-187).

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition'));
