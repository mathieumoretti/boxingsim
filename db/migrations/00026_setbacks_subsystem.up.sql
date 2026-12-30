-- +goose Up
-- MAT-198: Setbacks and comebacks — admit the new "setbacks" subsystem into
-- the ai_decisions CHECK constraint so setback-reaction decision records can be
-- logged. The constraint is dropped and re-added with the widened value set
-- (Postgres cannot add values to an existing CHECK in place); Down restores
-- the eight-value pre-MAT-198 set.

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement','fight_execution','setbacks'));

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.
-- Restore the eight-value subsystem set (pre-MAT-198).

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement','fight_execution'));