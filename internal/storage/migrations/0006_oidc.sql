-- SPDX-License-Identifier: MPL-2.0
-- OpenID Connect: linked external identities and pending sign-in states.

CREATE TABLE oidc_identities (
    id           TEXT    PRIMARY KEY,
    user_id      TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    issuer       TEXT    NOT NULL,
    subject      TEXT    NOT NULL,          -- "sub" claim, stable per issuer
    email        TEXT    NOT NULL DEFAULT '', -- for display only, never for matching
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    UNIQUE (issuer, subject)
) STRICT;

CREATE INDEX oidc_identities_user ON oidc_identities (user_id);

-- One row per started authorization request; consumed by the callback.
CREATE TABLE oidc_states (
    id         TEXT    PRIMARY KEY,         -- hash of the state parameter
    mode       TEXT    NOT NULL CHECK (mode IN ('login', 'link')),
    user_id    TEXT    REFERENCES users (id) ON DELETE CASCADE,
    nonce      TEXT    NOT NULL,
    verifier   TEXT    NOT NULL,            -- PKCE code verifier
    next_path  TEXT    NOT NULL DEFAULT '/',
    expires_at INTEGER NOT NULL
) STRICT;
