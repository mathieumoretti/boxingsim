-- +goose Up

ALTER TABLE boxers
    ADD COLUMN age INTEGER NOT NULL DEFAULT 21,
    ADD COLUMN age_as_of TIMESTAMPTZ;

ALTER TABLE boxers ADD CONSTRAINT boxers_age_check CHECK (age >= 0 AND age <= 100);

COMMENT ON COLUMN boxers.age IS 'Fighter age in whole years, last computed at age_as_of (ADR-010 §3)';
COMMENT ON COLUMN boxers.age_as_of IS 'Game time when age was last synced; NULL = age already current';

-- +goose Down

ALTER TABLE boxers DROP CONSTRAINT IF EXISTS boxers_age_check;
ALTER TABLE boxers DROP COLUMN IF EXISTS age_as_of;
ALTER TABLE boxers DROP COLUMN IF EXISTS age;
