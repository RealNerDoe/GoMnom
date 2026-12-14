-- SPDX-License-Identifier: MPL-2.0
-- A checked item that is no longer needed (e.g. its cooking was called
-- off) was bought anyway: it goes into the pantry once; stocked keeps
-- the amount booked (empty: not booked), so unchecking takes it out again.
-- The pantry log gets the reason 'obsolete' for that booking.
ALTER TABLE shopping_items ADD COLUMN stocked TEXT NOT NULL DEFAULT '';

CREATE TABLE pantry_log_new (
    id            TEXT    PRIMARY KEY,
    household_id  TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    ingredient_id TEXT    NOT NULL,
    unit          TEXT    NOT NULL,
    delta         TEXT    NOT NULL,   -- exact, signed
    reason        TEXT    NOT NULL CHECK (reason IN ('manual', 'cooked', 'obsolete')),
    ref           TEXT    NOT NULL,   -- e.g. week and slot of a cooking
    user_id       TEXT,
    created_at    INTEGER NOT NULL
) STRICT;

INSERT INTO pantry_log_new SELECT id, household_id, ingredient_id, unit, delta, reason, ref, user_id, created_at FROM pantry_log;
DROP TABLE pantry_log;
ALTER TABLE pantry_log_new RENAME TO pantry_log;
CREATE INDEX pantry_log_household ON pantry_log (household_id, created_at);
