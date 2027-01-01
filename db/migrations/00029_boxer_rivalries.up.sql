-- +goose Up
-- MAT-205: Rivalry model. Creates the boxer_rivalries table (canonical
-- boxer_a < boxer_b ordering + UNIQUE(pair) is the duplicate-pair guard), and
-- widens the world_events type taxonomy with 'rivalry_expired' and the
-- ai_decisions CHECK constraint with the 'rivalries' subsystem. CHECK values
-- cannot be added in place, so both constraints are dropped and re-added
-- (00025/00026/00028 pattern).

CREATE TABLE boxer_rivalries (
    id              SERIAL PRIMARY KEY,
    boxer_a         INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    boxer_b         INTEGER NOT NULL REFERENCES boxers(id) ON DELETE CASCADE,
    intensity       INTEGER NOT NULL DEFAULT 1 CHECK (intensity BETWEEN 1 AND 3),
    state           TEXT NOT NULL DEFAULT 'active' CHECK (state IN ('active', 'expired')),
    created_game_at TIMESTAMPTZ NOT NULL,
    updated_game_at TIMESTAMPTZ NOT NULL,
    rematch_count   INTEGER NOT NULL DEFAULT 0,

    -- Canonical pair ordering: the store sorts before insert so the UNIQUE
    -- constraint is a true pair guard against concurrent post-fight passes.
    CONSTRAINT boxer_rivalries_pair_ordered CHECK (boxer_a < boxer_b),
    UNIQUE (boxer_a, boxer_b)
);

CREATE INDEX idx_boxer_rivalries_a ON boxer_rivalries(boxer_a);
CREATE INDEX idx_boxer_rivalries_b ON boxer_rivalries(boxer_b);

-- Widen the world_events closed taxonomy (ADR-010 §7) with rivalry expiry.
ALTER TABLE world_events DROP CONSTRAINT we_type_check;
ALTER TABLE world_events
    ADD CONSTRAINT we_type_check CHECK (type IN (
        'fight_result', 'upset', 'rank_movement', 'retirement',
        'goal_achieved', 'rivalry_formed', 'rivalry_escalated',
        'goal_setback_comeback', 'career_milestone', 'rivalry_expired'
    ));

-- Admit the "rivalries" subsystem into the ai_decisions CHECK constraint.
ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement','fight_execution',
                         'setbacks','milestones','rivalries'));

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.
-- Restore the pre-MAT-205 CHECK sets and drop the rivalry table. Rows with
-- the new type/subsystem values must be removed first or the narrowed CHECKs
-- would fail to re-add.

DELETE FROM world_events WHERE type = 'rivalry_expired';
DELETE FROM ai_decisions WHERE subsystem = 'rivalries';

ALTER TABLE world_events DROP CONSTRAINT we_type_check;
ALTER TABLE world_events
    ADD CONSTRAINT we_type_check CHECK (type IN (
        'fight_result', 'upset', 'rank_movement', 'retirement',
        'goal_achieved', 'rivalry_formed', 'rivalry_escalated',
        'goal_setback_comeback', 'career_milestone'
    ));

ALTER TABLE ai_decisions DROP CONSTRAINT ai_decisions_subsystem_chk;
ALTER TABLE ai_decisions
    ADD CONSTRAINT ai_decisions_subsystem_chk
    CHECK (subsystem IN ('persona_generation','development','goals','decision_scoring',
                         'matchmaking','condition','retirement','fight_execution',
                         'setbacks','milestones'));

DROP INDEX IF EXISTS idx_boxer_rivalries_b;
DROP INDEX IF EXISTS idx_boxer_rivalries_a;
DROP TABLE IF EXISTS boxer_rivalries;