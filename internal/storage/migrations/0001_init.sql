-- SPDX-License-Identifier: MPL-2.0
-- Foundation tables. Domain tables follow in later migrations.

-- Stored responses for Idempotency-Key handling. A row with a NULL
-- status_code marks a request that is still being processed.
CREATE TABLE idempotency_keys (
    scope            TEXT    NOT NULL,
    key              TEXT    NOT NULL,
    method           TEXT    NOT NULL,
    path             TEXT    NOT NULL,
    request_hash     TEXT    NOT NULL,
    status_code      INTEGER,
    response_headers TEXT,             -- JSON object of replayed headers
    response_body    BLOB,
    created_at       INTEGER NOT NULL, -- unix milliseconds
    expires_at       INTEGER NOT NULL, -- unix milliseconds
    PRIMARY KEY (scope, key)
) STRICT;

CREATE INDEX idempotency_keys_expires ON idempotency_keys (expires_at);
