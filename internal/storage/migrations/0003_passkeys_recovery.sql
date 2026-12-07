-- SPDX-License-Identifier: MPL-2.0
-- Passkeys (WebAuthn), short-lived WebAuthn ceremonies and recovery codes.

CREATE TABLE webauthn_credentials (
    id            TEXT    PRIMARY KEY,
    user_id       TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    credential_id TEXT    NOT NULL UNIQUE,  -- base64url of the raw credential ID
    name          TEXT    NOT NULL,         -- label chosen by the user
    credential    TEXT    NOT NULL,         -- JSON of the verified credential (public key, flags, counter)
    created_at    INTEGER NOT NULL,
    last_used_at  INTEGER
) STRICT;

CREATE INDEX webauthn_credentials_user ON webauthn_credentials (user_id);

-- State between the begin and finish step of a WebAuthn ceremony. Rows are
-- deleted when the ceremony finishes (successfully or not) or expires.
CREATE TABLE webauthn_ceremonies (
    id         TEXT    PRIMARY KEY,
    user_id    TEXT    REFERENCES users (id) ON DELETE CASCADE, -- NULL for discoverable sign-in
    kind       TEXT    NOT NULL CHECK (kind IN ('register', 'login')),
    session    TEXT    NOT NULL,            -- JSON of the library's session data
    expires_at INTEGER NOT NULL
) STRICT;

CREATE INDEX webauthn_ceremonies_expiry ON webauthn_ceremonies (expires_at);

CREATE TABLE recovery_codes (
    id         TEXT    PRIMARY KEY,
    user_id    TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash  TEXT    NOT NULL UNIQUE,     -- SHA-256 of the normalized 80-bit code
    created_at INTEGER NOT NULL,
    used_at    INTEGER
) STRICT;

CREATE INDEX recovery_codes_user ON recovery_codes (user_id);
