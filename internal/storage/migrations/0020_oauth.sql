-- SPDX-License-Identifier: MPL-2.0
-- OAuth 2.1 for the remote MCP endpoint (ADR 0013). MCP clients act on
-- behalf of a person, in one household, with the scopes the person
-- consented to. Only hashes of codes and tokens are stored.

-- Clients: registered dynamically (RFC 7591) or known by the URL of their
-- metadata document (client ID metadata documents). Public clients only.
CREATE TABLE oauth_clients (
    id            TEXT    PRIMARY KEY,       -- generated ID, or the metadata document URL
    name          TEXT    NOT NULL,
    client_uri    TEXT    NOT NULL DEFAULT '',
    redirect_uris TEXT    NOT NULL,          -- JSON array
    kind          TEXT    NOT NULL CHECK (kind IN ('registered', 'metadata')),
    created_at    INTEGER NOT NULL,
    fetched_at    INTEGER,                   -- metadata documents: last fetch
    last_used_at  INTEGER
) STRICT;

-- Pending authorization requests between /oauth/authorize and the consent
-- page. Short-lived; the ID is a secret only the browser knows.
CREATE TABLE oauth_requests (
    id_hash        TEXT    PRIMARY KEY,
    client_id      TEXT    NOT NULL REFERENCES oauth_clients (id) ON DELETE CASCADE,
    redirect_uri   TEXT    NOT NULL,
    state          TEXT    NOT NULL DEFAULT '',
    scopes         TEXT    NOT NULL,         -- JSON array requested (may be empty)
    code_challenge TEXT    NOT NULL,
    resource       TEXT    NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL
) STRICT;

-- A person's consent for one client in one household.
CREATE TABLE oauth_grants (
    id           TEXT    PRIMARY KEY,
    client_id    TEXT    NOT NULL REFERENCES oauth_clients (id) ON DELETE CASCADE,
    user_id      TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    scopes       TEXT    NOT NULL,           -- JSON array
    resource     TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    revoked_at   INTEGER
) STRICT;

CREATE INDEX oauth_grants_user ON oauth_grants (user_id);
CREATE INDEX oauth_grants_household ON oauth_grants (household_id);
CREATE INDEX oauth_grants_client ON oauth_grants (client_id);

-- Authorization codes, access and refresh tokens of a grant.
CREATE TABLE oauth_tokens (
    id             TEXT    PRIMARY KEY,
    grant_id       TEXT    NOT NULL REFERENCES oauth_grants (id) ON DELETE CASCADE,
    kind           TEXT    NOT NULL CHECK (kind IN ('code', 'access', 'refresh')),
    token_hash     TEXT    NOT NULL UNIQUE,
    redirect_uri   TEXT    NOT NULL DEFAULT '', -- codes only
    code_challenge TEXT    NOT NULL DEFAULT '', -- codes only
    created_at     INTEGER NOT NULL,
    expires_at     INTEGER NOT NULL,
    used_at        INTEGER,                    -- codes and refresh tokens are single-use
    revoked_at     INTEGER
) STRICT;

CREATE INDEX oauth_tokens_grant ON oauth_tokens (grant_id);
CREATE INDEX oauth_tokens_expires ON oauth_tokens (expires_at);
