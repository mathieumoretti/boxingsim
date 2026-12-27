-- +goose Up
-- MAT-194: AI fight execution in the worker — admit the new "fight_execution"
-- subsystem into the ai_decisions CHECK constraint so executed-fight decision
-- records can be logged. The constraint is dropped and re-added with the
-- widened value set (Postgres cannot add values to an existing CHECK in
-- place); Down restores the seven-value set.

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement','fight_execution'));

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.
-- Restore the seven-value subsystem set (pre-MAT-194).

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement'));