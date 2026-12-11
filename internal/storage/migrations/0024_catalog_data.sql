-- SPDX-License-Identifier: MPL-2.0
-- Provenance of nutrition data, reference prices and currencies (ADR 0018).

-- Price observations: amounts in the smallest unit of their currency, where
-- the observation came from, and which AI app (if any) recorded it.
ALTER TABLE ingredient_prices RENAME COLUMN price_cents TO price_minor;
ALTER TABLE ingredient_prices ADD COLUMN currency TEXT NOT NULL DEFAULT 'EUR';
ALTER TABLE ingredient_prices ADD COLUMN source TEXT NOT NULL DEFAULT '';
ALTER TABLE ingredient_prices ADD COLUMN entered_via TEXT NOT NULL DEFAULT ''; -- name of the AI app or service account

-- Nutrition values: basis (official, manufacturer, estimated), saturated
-- fat, and who entered them (operator import, member, AI app).
ALTER TABLE ingredient_nutrition ADD COLUMN saturated_fat_g REAL;
ALTER TABLE ingredient_nutrition ADD COLUMN basis TEXT NOT NULL DEFAULT 'estimated'
    CHECK (basis IN ('official', 'manufacturer', 'estimated'));
ALTER TABLE ingredient_nutrition ADD COLUMN entered_via TEXT NOT NULL DEFAULT '';

-- Existing data: the operator's import is official; household values with
-- a reference most likely come from a label, the others are estimates.
UPDATE ingredient_nutrition SET basis = 'official', entered_via = 'operator' WHERE household_id = '';
UPDATE ingredient_nutrition SET basis = 'manufacturer' WHERE household_id <> '' AND source_ref <> '';

-- Reference prices: one per household and ingredient, researched or
-- estimated, never part of the price history. Never instance-wide.
CREATE TABLE reference_prices (
    household_id  TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    ingredient_id TEXT    NOT NULL,
    price_minor   INTEGER NOT NULL CHECK (price_minor >= 0),
    currency      TEXT    NOT NULL,
    amount        TEXT    NOT NULL,       -- exact, e.g. "500"
    unit          TEXT    NOT NULL,
    basis         TEXT    NOT NULL CHECK (basis IN ('researched', 'estimated')),
    source        TEXT    NOT NULL,
    source_ref    TEXT    NOT NULL DEFAULT '',
    region        TEXT    NOT NULL DEFAULT '',
    as_of         TEXT    NOT NULL,       -- ISO date
    updated_by    TEXT,
    entered_via   TEXT    NOT NULL DEFAULT '',
    updated_at    INTEGER NOT NULL,
    PRIMARY KEY (household_id, ingredient_id)
) STRICT, WITHOUT ROWID;
