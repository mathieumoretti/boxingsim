-- +goose Up
-- MAT-181: world event log (ADR-010 §6). Structured, classified domain events
-- shared with their triggering effect's transaction. The news table
-- (ADR-010 §7) is intentionally NOT created here — it belongs to MAT-192.

CREATE TABLE world_events (
    id              BIGSERIAL PRIMARY KEY,
    type            TEXT NOT NULL,      -- closed vocabulary (ADR-010 §7)
    importance      SMALLINT NOT NULL,
    actor_boxer_id  INTEGER,
    target_boxer_id INTEGER,
    fight_id        INTEGER,
    data            JSONB NOT NULL DEFAULT '{}',
    occurred_at     TIMESTAMPTZ NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),

    -- Closed taxonomy; no freeform types (ADR-010 §7).
    CONSTRAINT we_type_check CHECK (type IN (
        'fight_result', 'upset', 'rank_movement', 'retirement',
        'goal_achieved', 'rivalry_formed', 'rivalry_escalated'
    )),

    -- Importance is a small integer, not free text (ADR-010 §6).
    CONSTRAINT we_importance_check CHECK (importance IN (1, 2, 3)),

    CONSTRAINT we_actor_fkey  FOREIGN KEY (actor_boxer_id)  REFERENCES boxers(id) ON DELETE SET NULL,
    CONSTRAINT we_target_fkey FOREIGN KEY (target_boxer_id) REFERENCES boxers(id) ON DELETE SET NULL,
    CONSTRAINT we_fight_fkey  FOREIGN KEY (fight_id)        REFERENCES fights(id)  ON DELETE SET NULL
);

CREATE INDEX idx_we_occurred_at ON world_events (occurred_at DESC, id DESC);
CREATE INDEX idx_we_boxer_time  ON world_events (COALESCE(actor_boxer_id, target_boxer_id), occurred_at DESC);
CREATE INDEX idx_we_type_imp    ON world_events (type, importance);

-- +goose Down
DROP INDEX IF EXISTS idx_we_type_imp;
DROP INDEX IF EXISTS idx_we_boxer_time;
DROP INDEX IF EXISTS idx_we_occurred_at;
DROP TABLE IF EXISTS world_events;
