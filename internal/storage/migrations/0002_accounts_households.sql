-- SPDX-License-Identifier: MPL-2.0
-- Accounts, sessions, households, memberships and the audit log.
-- Timestamps are unix milliseconds (UTC). IDs are UUIDv7 strings.

CREATE TABLE users (
    id           TEXT    PRIMARY KEY,
    email        TEXT    NOT NULL,           -- normalized to lower case
    display_name TEXT    NOT NULL,
    locale       TEXT    NOT NULL DEFAULT 'en' CHECK (locale IN ('de', 'en')),
    created_at   INTEGER NOT NULL,
    updated_at   INTEGER NOT NULL,
    disabled_at  INTEGER
) STRICT;

CREATE UNIQUE INDEX users_email ON users (email);

CREATE TABLE password_credentials (
    user_id    TEXT    PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    hash       TEXT    NOT NULL,             -- Argon2id, PHC string format
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE sessions (
    id                  TEXT    PRIMARY KEY,
    token_hash          TEXT    NOT NULL UNIQUE, -- SHA-256 of the cookie value
    user_id             TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    csrf_token          TEXT    NOT NULL,
    method              TEXT    NOT NULL,        -- password, passkey, oidc
    user_agent          TEXT    NOT NULL DEFAULT '',
    created_at          INTEGER NOT NULL,
    last_seen_at        INTEGER NOT NULL,
    authenticated_at    INTEGER NOT NULL,        -- last (re)authentication
    expires_at          INTEGER NOT NULL,        -- sliding idle expiry
    absolute_expires_at INTEGER NOT NULL
) STRICT;

CREATE INDEX sessions_user ON sessions (user_id);
CREATE INDEX sessions_expiry ON sessions (expires_at);

CREATE TABLE households (
    id         TEXT    PRIMARY KEY,
    name       TEXT    NOT NULL,
    timezone   TEXT    NOT NULL,
    profile    TEXT    NOT NULL,             -- JSON, validated by the application
    version    INTEGER NOT NULL DEFAULT 1,   -- optimistic concurrency (ETag)
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL
) STRICT;

CREATE TABLE memberships (
    household_id TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    user_id      TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role         TEXT    NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    allergens    TEXT    NOT NULL DEFAULT '[]', -- JSON array, hard rules
    created_at   INTEGER NOT NULL,
    PRIMARY KEY (household_id, user_id)
) STRICT;

CREATE INDEX memberships_user ON memberships (user_id);

-- Security-relevant actions. Never contains secrets; actor and target IDs
-- are kept as plain values so entries survive deleted users.
CREATE TABLE audit_events (
    id            TEXT    PRIMARY KEY,
    household_id  TEXT    REFERENCES households (id) ON DELETE CASCADE,
    actor_user_id TEXT,
    action        TEXT    NOT NULL,
    target_type   TEXT    NOT NULL DEFAULT '',
    target_id     TEXT    NOT NULL DEFAULT '',
    result        TEXT    NOT NULL DEFAULT 'success',
    details       TEXT    NOT NULL DEFAULT '{}',
    created_at    INTEGER NOT NULL
) STRICT;

CREATE INDEX audit_events_household ON audit_events (household_id, id);
CREATE INDEX audit_events_actor ON audit_events (actor_user_id, id);
