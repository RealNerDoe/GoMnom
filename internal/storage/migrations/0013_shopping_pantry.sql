-- SPDX-License-Identifier: MPL-2.0
-- Shopping lists per week (recomputed from the plan; checked state and
-- manual items survive) and the household pantry.

CREATE TABLE shopping_lists (
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    week         TEXT    NOT NULL,
    plan_version INTEGER NOT NULL,
    summary      TEXT    NOT NULL,   -- JSON: totals of the last computation
    version      INTEGER NOT NULL,   -- bumped on every change (sync, SSE)
    computed_at  INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (household_id, week)
) STRICT, WITHOUT ROWID;

CREATE TABLE shopping_items (
    id             TEXT    PRIMARY KEY,
    household_id   TEXT    NOT NULL,
    week           TEXT    NOT NULL,
    key            TEXT    NOT NULL,   -- ingredient + unit; manual:<id>
    ingredient_id  TEXT,
    name           TEXT    NOT NULL,
    category       TEXT    NOT NULL,
    unit           TEXT    NOT NULL,   -- g, ml, piece, '' for to taste/review/manual text
    computed       TEXT,               -- JSON of the computed amounts; NULL for manual items
    manual         INTEGER NOT NULL CHECK (manual IN (0, 1)),
    amount         TEXT    NOT NULL,   -- manual amount (free text, e.g. "2 Packungen")
    checked        INTEGER NOT NULL CHECK (checked IN (0, 1)),
    checked_by     TEXT,
    checked_at     INTEGER,
    checked_buy    TEXT,               -- what was to buy when it was checked
    conflict       INTEGER NOT NULL DEFAULT 0 CHECK (conflict IN (0, 1)), -- more needed since checked
    obsolete       INTEGER NOT NULL DEFAULT 0 CHECK (obsolete IN (0, 1)), -- checked, but no longer needed
    version        INTEGER NOT NULL,
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    FOREIGN KEY (household_id, week) REFERENCES shopping_lists (household_id, week) ON DELETE CASCADE,
    UNIQUE (household_id, week, key)
) STRICT;

CREATE TABLE pantry_items (
    household_id  TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    ingredient_id TEXT    NOT NULL,
    unit          TEXT    NOT NULL CHECK (unit IN ('g', 'ml', 'piece')),
    amount        TEXT    NOT NULL,   -- exact, ≥ 0
    min_amount    TEXT,               -- restock below this (optional)
    version       INTEGER NOT NULL,
    updated_by    TEXT,
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (household_id, ingredient_id, unit)
) STRICT, WITHOUT ROWID;

CREATE TABLE pantry_log (
    id            TEXT    PRIMARY KEY,
    household_id  TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    ingredient_id TEXT    NOT NULL,
    unit          TEXT    NOT NULL,
    delta         TEXT    NOT NULL,   -- exact, signed
    reason        TEXT    NOT NULL CHECK (reason IN ('manual', 'cooked')),
    ref           TEXT    NOT NULL,   -- e.g. week and slot of a cooking
    user_id       TEXT,
    created_at    INTEGER NOT NULL
) STRICT;

CREATE INDEX pantry_log_household ON pantry_log (household_id, created_at);

CREATE TABLE cooked (
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    week         TEXT    NOT NULL,
    slot_index   INTEGER NOT NULL,
    cooked_by    TEXT,
    cooked_at    INTEGER NOT NULL,
    PRIMARY KEY (household_id, week, slot_index)
) STRICT, WITHOUT ROWID;
