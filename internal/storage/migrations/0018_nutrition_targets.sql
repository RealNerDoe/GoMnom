-- SPDX-License-Identifier: MPL-2.0
-- A household's target for the energy split of its planned meals
-- (protein, fat, carbs, fiber density, tolerances). JSON, see
-- internal/macros. No row means the defaults, which are off.

CREATE TABLE nutrition_targets (
    household_id TEXT    PRIMARY KEY REFERENCES households (id) ON DELETE CASCADE,
    target       TEXT    NOT NULL,
    version      INTEGER NOT NULL,
    updated_by   TEXT,
    updated_at   INTEGER NOT NULL
) STRICT;
