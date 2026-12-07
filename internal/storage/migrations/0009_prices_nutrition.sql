-- SPDX-License-Identifier: MPL-2.0
-- Household prices (with history) and nutrition data per 100 g. Missing
-- values are NULL, never 0: an unknown price must not look free.

CREATE TABLE ingredient_prices (
    id            TEXT    PRIMARY KEY,
    household_id  TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    ingredient_id TEXT    NOT NULL,
    price_cents   INTEGER NOT NULL CHECK (price_cents >= 0),
    amount        TEXT    NOT NULL,       -- exact, e.g. "500"
    unit          TEXT    NOT NULL,       -- g, kg, ml, l, piece, can, pack, bunch
    store         TEXT    NOT NULL,
    observed_on   TEXT    NOT NULL,       -- ISO date
    created_by    TEXT,
    created_at    INTEGER NOT NULL
) STRICT;

CREATE INDEX ingredient_prices_lookup ON ingredient_prices (household_id, ingredient_id, observed_on DESC, created_at DESC);

-- household_id '' holds instance-wide data imported by the operator;
-- a household's own row overrides it.
CREATE TABLE ingredient_nutrition (
    household_id  TEXT    NOT NULL,
    ingredient_id TEXT    NOT NULL,
    kcal          REAL,
    protein_g     REAL,
    fat_g         REAL,
    carbs_g       REAL,
    sugar_g       REAL,
    fiber_g       REAL,
    salt_g        REAL,
    source        TEXT    NOT NULL,
    source_ref    TEXT    NOT NULL,       -- e.g. a database ID
    as_of         TEXT    NOT NULL,       -- ISO date or month of the data
    updated_by    TEXT,
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (household_id, ingredient_id)
) STRICT, WITHOUT ROWID;
