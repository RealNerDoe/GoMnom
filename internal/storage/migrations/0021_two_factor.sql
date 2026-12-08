-- SPDX-License-Identifier: MPL-2.0
-- Two-factor authentication (ADR 0016): TOTP for password sign-ins.

-- At most one TOTP device per account. The secret is encrypted with
-- AES-256-GCM (key from GOMNOM_TOTP_KEY or an instance secret); it cannot
-- be hashed because the server needs it to verify codes. Unconfirmed rows
-- are a setup in progress and do not count as a second factor.
CREATE TABLE totp_credentials (
    user_id      TEXT    PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret       TEXT    NOT NULL,           -- sealed, bound to user_id
    last_step    INTEGER NOT NULL DEFAULT 0, -- last accepted time step (no replay)
    created_at   INTEGER NOT NULL,
    confirmed_at INTEGER
) STRICT;

-- A password was correct, the second factor is still missing. Only the
-- hash of the token is stored; it is valid for five minutes and five
-- attempts. No session exists before the second factor is confirmed.
CREATE TABLE pending_logins (
    token_hash TEXT    PRIMARY KEY,
    user_id    TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    user_agent TEXT    NOT NULL DEFAULT '',
    attempts   INTEGER NOT NULL DEFAULT 0,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
) STRICT;

CREATE INDEX pending_logins_expiry ON pending_logins (expires_at);

-- WebAuthn ceremonies get a third kind: a passkey as second factor after
-- the password. The rows are short-lived, so the table is rebuilt empty.
DROP TABLE webauthn_ceremonies;
CREATE TABLE webauthn_ceremonies (
    id         TEXT    PRIMARY KEY,
    user_id    TEXT    REFERENCES users (id) ON DELETE CASCADE, -- NULL for discoverable sign-in
    kind       TEXT    NOT NULL CHECK (kind IN ('register', 'login', 'second-factor')),
    session    TEXT    NOT NULL,            -- JSON of the library's session data
    expires_at INTEGER NOT NULL
) STRICT;

CREATE INDEX webauthn_ceremonies_expiry ON webauthn_ceremonies (expires_at);
