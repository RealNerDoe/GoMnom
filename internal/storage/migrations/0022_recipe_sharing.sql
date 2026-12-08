-- gomnom:no-foreign-keys
-- SPDX-License-Identifier: MPL-2.0
-- Sharing recipes by invitation (ADR 0015).

-- recipes gets the origin 'shared' and the reference to the original.
-- origin has a CHECK constraint, so the table is rebuilt (SQLite cannot
-- change constraints in place). copied_from_* has no foreign key on
-- purpose: the copy stays when the original or its household is deleted,
-- and the reference opens no way back to the sharing household.
CREATE TABLE recipes_new (
    id                  TEXT    PRIMARY KEY,
    household_id        TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    current_version     INTEGER NOT NULL,
    title               TEXT    NOT NULL,       -- of the current version
    sort_key            TEXT    NOT NULL,       -- folded title for ordering
    origin              TEXT    NOT NULL CHECK (origin IN ('manual', 'seed', 'import', 'url', 'agent', 'shared')),
    source_url          TEXT,                   -- for URL imports (and shared copies of them)
    total_minutes       INTEGER NOT NULL,
    active_minutes      INTEGER NOT NULL,
    servings            INTEGER NOT NULL,
    batch_suitable      INTEGER NOT NULL CHECK (batch_suitable IN (0, 1)),
    unmapped            INTEGER NOT NULL,       -- unmapped lines in the current version
    created_by          TEXT,
    created_at          INTEGER NOT NULL,
    updated_at          INTEGER NOT NULL,
    deleted_at          INTEGER,
    copied_from_recipe  TEXT,                   -- shared copies: original recipe ID (not resolvable)
    copied_from_version INTEGER,                -- shared copies: version that was shared
    shared_by           TEXT                    -- shared copies: name of the sharing household when saved
) STRICT;

INSERT INTO recipes_new (id, household_id, current_version, title, sort_key, origin, source_url, total_minutes, active_minutes,
    servings, batch_suitable, unmapped, created_by, created_at, updated_at, deleted_at)
SELECT id, household_id, current_version, title, sort_key, origin, source_url, total_minutes, active_minutes,
    servings, batch_suitable, unmapped, created_by, created_at, updated_at, deleted_at
FROM recipes;

DROP TABLE recipes;
ALTER TABLE recipes_new RENAME TO recipes;

CREATE INDEX recipes_household ON recipes (household_id, deleted_at, sort_key, id);
CREATE INDEX recipes_copied_from ON recipes (household_id, copied_from_recipe, copied_from_version) WHERE copied_from_recipe IS NOT NULL;

-- Recipe invitations: one recipe in one version, reusable until they
-- expire or are revoked. Only the token hash is stored. The sharing
-- household sees how often an invitation was accepted, never by whom.
CREATE TABLE recipe_shares (
    id             TEXT    PRIMARY KEY,
    token_hash     TEXT    NOT NULL UNIQUE,
    household_id   TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    recipe_id      TEXT    NOT NULL REFERENCES recipes (id) ON DELETE CASCADE,
    recipe_version INTEGER NOT NULL,
    include_source INTEGER NOT NULL CHECK (include_source IN (0, 1)),
    created_by     TEXT    NOT NULL,
    created_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL,
    revoked_at     INTEGER,
    accepted_count INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE INDEX recipe_shares_recipe ON recipe_shares (household_id, recipe_id, created_at);
