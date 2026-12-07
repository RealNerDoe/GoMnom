-- SPDX-License-Identifier: MPL-2.0
-- Ratings after eating, explicit preferences and recommendation
-- settings. A rating belongs to one cooking (a batch: week and slot), so
-- leftover days never add a second one. Explicit preferences are what a
-- member said; derived values are computed from ratings and never
-- written here. Neither changes allergies or other hard rules.

CREATE TABLE ratings (
    household_id   TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    week           TEXT    NOT NULL,
    slot_index     INTEGER NOT NULL,
    user_id        TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    recipe_id      TEXT    NOT NULL,
    recipe_version INTEGER NOT NULL,
    taste          INTEGER CHECK (taste BETWEEN 1 AND 5),
    effort         TEXT    CHECK (effort IN ('easy', 'normal', 'too_much')),
    repeat_wish    TEXT    CHECK (repeat_wish IN ('yes', 'maybe', 'no')),
    comment        TEXT    NOT NULL DEFAULT '',  -- private to the member
    skipped        INTEGER NOT NULL DEFAULT 0 CHECK (skipped IN (0, 1)),
    created_at     INTEGER NOT NULL,
    updated_at     INTEGER NOT NULL,
    PRIMARY KEY (household_id, week, slot_index, user_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX ratings_recipe ON ratings (household_id, recipe_id);
CREATE INDEX ratings_user ON ratings (user_id, updated_at);

CREATE TABLE member_preferences (
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    user_id      TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind         TEXT    NOT NULL CHECK (kind IN ('tag', 'ingredient')),
    key          TEXT    NOT NULL,
    value        TEXT    NOT NULL CHECK (value IN ('like', 'dislike')),
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (household_id, user_id, kind, key)
) STRICT, WITHOUT ROWID;

CREATE TABLE recommendation_settings (
    household_id TEXT    PRIMARY KEY REFERENCES households (id) ON DELETE CASCADE,
    settings     TEXT    NOT NULL,       -- JSON, see internal/ranking
    version      INTEGER NOT NULL,
    updated_by   TEXT,
    updated_at   INTEGER NOT NULL
) STRICT;

-- Why the archive proposed a recipe (score terms and mix bucket).
ALTER TABLE cycle_proposals ADD COLUMN explanation TEXT NOT NULL DEFAULT '';

