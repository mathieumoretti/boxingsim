-- +goose Up
-- SQL in this section is executed when the migration is applied.

-- MAT-180: AI persona model. 1:1 with boxers; present only for AI boxers
-- (the absence of a row is the "not an AI boxer" signal). See adr/010-ai-career-domain-model.md §6.

CREATE TABLE personas (
    boxer_id    INTEGER PRIMARY KEY REFERENCES boxers(id) ON DELETE CASCADE,
    archetype   TEXT NOT NULL,
    aggression  REAL NOT NULL DEFAULT 50 CHECK (aggression BETWEEN 0 AND 100),
    discipline  REAL NOT NULL DEFAULT 50 CHECK (discipline BETWEEN 0 AND 100),
    ambition    REAL NOT NULL DEFAULT 50 CHECK (ambition BETWEEN 0 AND 100),
    caution     REAL NOT NULL DEFAULT 50 CHECK (caution BETWEEN 0 AND 100),
    potential   REAL NOT NULL DEFAULT 50 CHECK (potential BETWEEN 0 AND 100),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_personas_archetype ON personas(archetype);

-- +goose Down
-- SQL in this section is executed when the migration is rolled back.

DROP INDEX IF EXISTS idx_personas_archetype;
DROP TABLE IF EXISTS personas;
