-- +goose Up
-- MAT-186: AI condition manager — admit the new "condition" subsystem into the
-- ai_decisions CHECK constraint so condition decisions can be logged.
-- Up-only migration, matching repo convention (00001-00020).
-- The constraint is dropped and re-added with the widened value set (Postgres
-- cannot add values to an existing CHECK in place).

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition'));
