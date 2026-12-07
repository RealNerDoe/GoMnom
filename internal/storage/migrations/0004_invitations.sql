-- SPDX-License-Identifier: MPL-2.0
-- One-time invitation links into a household. Only the token hash is stored.

CREATE TABLE invitations (
    id          TEXT    PRIMARY KEY,
    household_id TEXT   NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    token_hash  TEXT    NOT NULL UNIQUE,
    role        TEXT    NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    label       TEXT    NOT NULL DEFAULT '',  -- e.g. the invitee's first name
    created_by  TEXT    NOT NULL,
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL,
    accepted_at INTEGER,
    accepted_by TEXT,
    revoked_at  INTEGER
) STRICT;

CREATE INDEX invitations_household ON invitations (household_id, created_at);
