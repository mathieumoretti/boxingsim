-- +goose Up
-- MAT-199: Career milestone pipeline. Creates the boxer_milestones audit table
-- (UNIQUE(boxer_id, kind) is the per-kind idempotency guard), widens the
-- world_events type taxonomy with 'career_milestone', and admits the new
-- "milestones" subsystem into the ai_decisions CHECK constraint. CHECK values
-- cannot be added in place, so both constraints are dropped and re-added
-- (00025/00026 pattern).

CREATE TABLE boxer_milestones (
    id          SERIAL PRIMARY KEY,
    boxer_id    INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL CHECK (kind IN (
                   'first_win', 'first_ko', 'streak_3', 'loss_to_higher_ranked'
               )),
    streak      INTEGER NOT NULL DEFAULT 0,
    fight_id    INTEGER REFERENCES fights(id) ON DELETE SET NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- One row per (boxer, kind): the anti-double-application guard.
    UNIQUE (boxer_id, kind)
);

CREATE INDEX idx_boxer_milestones_boxer ON boxer_milestones(boxer_id);

-- Widen the world_events closed taxonomy (ADR-010 §7) with career milestones.
ALTER TABLE world_events DROP CONSTRAINT we_type_check;
ALTER TABLE world_events
    ADD CONSTRAINT we_type_check CHECK (type IN (
        'fight_result', 'upset', 'rank_movement', 'retirement',
        'goal_achieved', 'rivalry_formed', 'rivalry_escalated',
        'goal_setback_comeback', 'career_milestone'
    ));

-- Admit the "milestones" subsystem into the ai_decisions CHECK constraint.
ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement','fight_execution',
                         'setbacks','milestones'));

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.
-- Restore the pre-MAT-199 CHECK sets and drop the milestone table. Rows with
-- the new type/subsystem values must be removed first or the narrowed CHECKs
-- would fail to re-add.

DELETE FROM world_events WHERE type = 'career_milestone';
DELETE FROM ai_decisions WHERE subsystem = 'milestones';

ALTER TABLE world_events DROP CONSTRAINT we_type_check;
ALTER TABLE world_events
    ADD CONSTRAINT we_type_check CHECK (type IN (
        'fight_result', 'upset', 'rank_movement', 'retirement',
        'goal_achieved', 'rivalry_formed', 'rivalry_escalated',
        'goal_setback_comeback'
    ));

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement','fight_execution','setbacks'));

DROP INDEX IF EXISTS idx_boxer_milestones_boxer;
DROP TABLE IF EXISTS boxer_milestones;