-- SPDX-License-Identifier: MPL-2.0
-- Ingredient catalog: built-ins (household_id NULL, synced from the
-- embedded seed/catalog.json at startup) and custom ingredients of a
-- household. Exact factors are stored as rational strings ("23/25").

CREATE TABLE ingredients (
    id               TEXT    PRIMARY KEY,
    household_id     TEXT    REFERENCES households (id) ON DELETE CASCADE,
    name_de          TEXT    NOT NULL,       -- '' when only English is known
    name_en          TEXT    NOT NULL,
    synonyms         TEXT    NOT NULL,       -- JSON array, lower case
    dimension        TEXT    NOT NULL CHECK (dimension IN ('mass', 'volume', 'count')),
    category         TEXT    NOT NULL,
    grams_per_piece  TEXT,
    density_g_per_ml TEXT,
    packages         TEXT    NOT NULL,       -- JSON array of {unit, amount, contentUnit}
    allergens        TEXT    NOT NULL,       -- JSON array
    excludes_diets   TEXT    NOT NULL,       -- JSON array
    purchased        INTEGER NOT NULL CHECK (purchased IN (0, 1)),
    retired          INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
    version          INTEGER NOT NULL,
    created_by       TEXT,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    CHECK (name_de <> '' OR name_en <> '')
) STRICT;

CREATE INDEX ingredients_household ON ingredients (household_id);

-- Digest of the last synced built-in catalog, so unchanged catalogs are
-- not rewritten on every start.
CREATE TABLE catalog_state (
    id         INTEGER PRIMARY KEY CHECK (id = 1),
    digest     TEXT    NOT NULL,
    synced_at  INTEGER NOT NULL
) STRICT;
