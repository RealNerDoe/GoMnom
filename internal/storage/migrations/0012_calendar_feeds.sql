-- SPDX-License-Identifier: MPL-2.0
-- Personal iCal feeds (E19): opt-in per user and household, secret URL,
-- dish names only, revocable. Only token hashes are stored.

CREATE TABLE calendar_feeds (
    id           TEXT    PRIMARY KEY,
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    user_id      TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash   TEXT    NOT NULL UNIQUE,
    token_hint   TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER
) STRICT;

CREATE UNIQUE INDEX calendar_feeds_owner ON calendar_feeds (household_id, user_id);
