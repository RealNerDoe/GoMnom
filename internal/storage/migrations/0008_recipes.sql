-- SPDX-License-Identifier: MPL-2.0
-- Recipes with immutable versions. The recipe row holds metadata and
-- denormalized fields of the current version for listing and filtering;
-- the content of every version is kept as JSON and never changed.

CREATE TABLE recipes (
    id              TEXT    PRIMARY KEY,
    household_id    TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    current_version INTEGER NOT NULL,
    title           TEXT    NOT NULL,       -- of the current version
    sort_key        TEXT    NOT NULL,       -- folded title for ordering
    origin          TEXT    NOT NULL CHECK (origin IN ('manual', 'seed', 'import', 'url', 'agent')),
    source_url      TEXT,                   -- for URL imports
    total_minutes   INTEGER NOT NULL,
    active_minutes  INTEGER NOT NULL,
    servings        INTEGER NOT NULL,
    batch_suitable  INTEGER NOT NULL CHECK (batch_suitable IN (0, 1)),
    unmapped        INTEGER NOT NULL,       -- unmapped lines in the current version
    created_by      TEXT,
    created_at      INTEGER NOT NULL,
    updated_at      INTEGER NOT NULL,
    deleted_at      INTEGER
) STRICT;

CREATE INDEX recipes_household ON recipes (household_id, deleted_at, sort_key, id);

CREATE TABLE recipe_versions (
    recipe_id               TEXT    NOT NULL REFERENCES recipes (id) ON DELETE CASCADE,
    number                  INTEGER NOT NULL CHECK (number >= 1),
    content                 TEXT    NOT NULL,   -- JSON, see internal/recipe
    note                    TEXT    NOT NULL,   -- what changed
    created_by              TEXT,               -- user, or NULL
    created_by_service      TEXT,               -- service account, or NULL
    created_at              INTEGER NOT NULL,
    PRIMARY KEY (recipe_id, number)
) STRICT;

CREATE TRIGGER recipe_versions_immutable BEFORE UPDATE ON recipe_versions
BEGIN
    SELECT RAISE(ABORT, 'recipe versions are immutable');
END;

-- Current version only: tags, devices and ingredients for filters and
-- for "is this ingredient in use".
CREATE TABLE recipe_tags (
    recipe_id TEXT NOT NULL REFERENCES recipes (id) ON DELETE CASCADE,
    tag       TEXT NOT NULL,
    PRIMARY KEY (recipe_id, tag)
) STRICT, WITHOUT ROWID;

CREATE INDEX recipe_tags_tag ON recipe_tags (tag);

CREATE TABLE recipe_devices (
    recipe_id TEXT NOT NULL REFERENCES recipes (id) ON DELETE CASCADE,
    device    TEXT NOT NULL,
    PRIMARY KEY (recipe_id, device)
) STRICT, WITHOUT ROWID;

CREATE TABLE recipe_ingredients (
    recipe_id     TEXT NOT NULL REFERENCES recipes (id) ON DELETE CASCADE,
    ingredient_id TEXT NOT NULL,
    PRIMARY KEY (recipe_id, ingredient_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX recipe_ingredients_ingredient ON recipe_ingredients (ingredient_id);

CREATE TABLE recipe_favorites (
    recipe_id  TEXT    NOT NULL REFERENCES recipes (id) ON DELETE CASCADE,
    user_id    TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (recipe_id, user_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX recipe_favorites_user ON recipe_favorites (user_id);

-- Recurring favorite dishes (E18): due rules produce a marked suggestion
-- in the vote; they never bypass it.
CREATE TABLE recipe_recurrences (
    recipe_id   TEXT    PRIMARY KEY REFERENCES recipes (id) ON DELETE CASCADE,
    every_weeks INTEGER NOT NULL CHECK (every_weeks BETWEEN 1 AND 52),
    created_by  TEXT,
    created_at  INTEGER NOT NULL,
    updated_at  INTEGER NOT NULL
) STRICT;

CREATE VIRTUAL TABLE recipe_search USING fts5 (
    recipe_id UNINDEXED,
    title,
    body,
    tokenize = 'unicode61 remove_diacritics 2'
);
