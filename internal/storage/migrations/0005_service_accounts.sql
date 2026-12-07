-- SPDX-License-Identifier: MPL-2.0
-- Household-bound service accounts (agents, integrations) with scoped
-- bearer tokens. Only token hashes are stored.

CREATE TABLE service_accounts (
    id           TEXT    PRIMARY KEY,
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    name         TEXT    NOT NULL,
    scopes       TEXT    NOT NULL,           -- JSON array of scope names
    created_by   TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL
) STRICT;

CREATE INDEX service_accounts_household ON service_accounts (household_id);

CREATE TABLE service_tokens (
    id                 TEXT    PRIMARY KEY,
    service_account_id TEXT    NOT NULL REFERENCES service_accounts (id) ON DELETE CASCADE,
    token_hash         TEXT    NOT NULL UNIQUE,
    token_hint         TEXT    NOT NULL,     -- first characters, to recognize a token
    created_at         INTEGER NOT NULL,
    expires_at         INTEGER NOT NULL,
    last_used_at       INTEGER,
    revoked_at         INTEGER
) STRICT;

CREATE INDEX service_tokens_account ON service_tokens (service_account_id);
