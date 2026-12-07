-- SPDX-License-Identifier: MPL-2.0
-- Meal plans with versions and the absences that shape their portions.
-- A plan version is never changed; a change stores version n+1.

CREATE TABLE meal_plans (
    id           TEXT    PRIMARY KEY,
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    cycle_id     TEXT    NOT NULL REFERENCES cycles (id) ON DELETE CASCADE,
    week         TEXT    NOT NULL,
    version      INTEGER NOT NULL CHECK (version >= 1),
    plan         TEXT    NOT NULL,   -- JSON, see internal/service/plans.go
    reason       TEXT    NOT NULL CHECK (reason IN ('published', 'absence', 'change', 'override')),
    created_by   TEXT,
    created_at   INTEGER NOT NULL,
    UNIQUE (cycle_id, version)
) STRICT;

CREATE INDEX meal_plans_week ON meal_plans (household_id, week, version);

CREATE TRIGGER meal_plans_immutable BEFORE UPDATE ON meal_plans
BEGIN
    SELECT RAISE(ABORT, 'meal plan versions are immutable');
END;

CREATE TABLE absences (
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    user_id      TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    day          TEXT    NOT NULL,   -- ISO date in the household's time zone
    created_at   INTEGER NOT NULL,
    PRIMARY KEY (household_id, user_id, day)
) STRICT, WITHOUT ROWID;
