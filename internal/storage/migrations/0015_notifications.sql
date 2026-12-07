-- SPDX-License-Identifier: MPL-2.0
-- Notifications: the outbox is fanned out into one delivery per member,
-- channel and target. A delivery's dedupe key makes the fan-out
-- idempotent; quiet hours postpone a delivery, they never drop it.

-- Marks outbox events that must exist only once (e.g. the reminder of a
-- cycle).
ALTER TABLE outbox ADD COLUMN dedupe_key TEXT;
CREATE UNIQUE INDEX outbox_dedupe ON outbox (dedupe_key) WHERE dedupe_key IS NOT NULL;

-- E-mail addresses receive notifications only after confirmation.
ALTER TABLE users ADD COLUMN email_verified_at INTEGER;

CREATE TABLE email_verifications (
    token_hash TEXT    PRIMARY KEY,
    user_id    TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    email      TEXT    NOT NULL,          -- the address the link confirms
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;

CREATE INDEX email_verifications_user ON email_verifications (user_id);

-- Per member: e-mail on or off and quiet hours ("HH:MM", local time of
-- the household that sends; equal or empty means none).
CREATE TABLE notification_prefs (
    user_id       TEXT    PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    email_enabled INTEGER NOT NULL CHECK (email_enabled IN (0, 1)),
    quiet_start   TEXT    NOT NULL DEFAULT '',
    quiet_end     TEXT    NOT NULL DEFAULT '',
    updated_at    INTEGER NOT NULL
) STRICT;

-- Per household: channels and audience per event (JSON).
CREATE TABLE notification_settings (
    household_id TEXT    PRIMARY KEY REFERENCES households (id) ON DELETE CASCADE,
    settings     TEXT    NOT NULL,
    version      INTEGER NOT NULL,
    updated_by   TEXT,
    updated_at   INTEGER NOT NULL
) STRICT;

CREATE TABLE push_subscriptions (
    id              TEXT    PRIMARY KEY,
    user_id         TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    endpoint        TEXT    NOT NULL UNIQUE,
    p256dh          TEXT    NOT NULL,
    auth            TEXT    NOT NULL,
    label           TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    last_success_at INTEGER,
    last_error      TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE INDEX push_subscriptions_user ON push_subscriptions (user_id);

CREATE TABLE notifications (
    id              TEXT    PRIMARY KEY,
    outbox_id       INTEGER,                -- NULL for test messages
    household_id    TEXT    REFERENCES households (id) ON DELETE CASCADE,
    user_id         TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    channel         TEXT    NOT NULL CHECK (channel IN ('push', 'email')),
    target          TEXT    NOT NULL,       -- push subscription ID or e-mail address
    event           TEXT    NOT NULL,
    dedupe_key      TEXT    NOT NULL UNIQUE,
    title           TEXT    NOT NULL,
    body            TEXT    NOT NULL,
    path            TEXT    NOT NULL DEFAULT '', -- deep link path, made absolute when sent
    status          TEXT    NOT NULL CHECK (status IN ('pending', 'sent', 'failed', 'canceled')),
    attempts        INTEGER NOT NULL DEFAULT 0,
    next_attempt_at INTEGER NOT NULL,       -- postponed by quiet hours and backoff
    deferred        INTEGER NOT NULL DEFAULT 0 CHECK (deferred IN (0, 1)), -- held back by quiet hours
    last_error      TEXT    NOT NULL DEFAULT '',
    created_at      INTEGER NOT NULL,
    sent_at         INTEGER
) STRICT;

CREATE INDEX notifications_due ON notifications (status, next_attempt_at);
CREATE INDEX notifications_user ON notifications (user_id, created_at);

-- Keys the instance generates itself, e.g. VAPID.
CREATE TABLE instance_secrets (
    name       TEXT    PRIMARY KEY,
    value      TEXT    NOT NULL,
    created_at INTEGER NOT NULL
) STRICT;
