-- SPDX-License-Identifier: MPL-2.0
-- AI jobs for agents and the internal provider worker, the per-household
-- opt-in with its monthly budget, and the usage of direct providers.
-- Leases live here with their expiry, so a restart never resets them;
-- only the lease token's hash is stored.

CREATE TABLE ai_settings (
    household_id      TEXT    PRIMARY KEY REFERENCES households (id) ON DELETE CASCADE,
    enabled           INTEGER NOT NULL CHECK (enabled IN (0, 1)),       -- opt-in (E21)
    budget_cents      INTEGER NOT NULL CHECK (budget_cents BETWEEN 0 AND 100000), -- per calendar month
    recipes_per_cycle INTEGER NOT NULL CHECK (recipes_per_cycle BETWEEN 0 AND 10),
    version           INTEGER NOT NULL,
    updated_by        TEXT,
    updated_at        INTEGER NOT NULL
) STRICT;

CREATE TABLE ai_jobs (
    id               TEXT    PRIMARY KEY,
    household_id     TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    kind             TEXT    NOT NULL CHECK (kind IN ('recipe.generate', 'mealplan.suggest_order', 'ingredient.suggest_mapping')),
    subject          TEXT    NOT NULL,   -- what the job is about: cycle, plan version or recipe version
    status           TEXT    NOT NULL CHECK (status IN ('pending', 'leased', 'completed', 'failed', 'expired', 'canceled')),
    schema_version   INTEGER NOT NULL,
    input            TEXT    NOT NULL,   -- JSON snapshot handed to the worker
    attempts         INTEGER NOT NULL DEFAULT 0,
    max_attempts     INTEGER NOT NULL,
    corrections      INTEGER NOT NULL DEFAULT 0, -- rejected results in the current lease
    lease_hash       TEXT,               -- sha256 of the lease token; kept after completion for idempotency
    lease_expires_at INTEGER,
    leased_by        TEXT    NOT NULL DEFAULT '', -- service account ID or "internal"
    deadline_at      INTEGER NOT NULL,   -- results after this are discarded
    result           TEXT,               -- JSON, as accepted
    produced_by      TEXT    NOT NULL DEFAULT '', -- agent name, or provider/model and prompt version
    error            TEXT    NOT NULL DEFAULT '',
    resolution       TEXT    NOT NULL DEFAULT '' CHECK (resolution IN ('', 'applied', 'dismissed')), -- suggestions
    resolved_by      TEXT,
    completed_at     INTEGER,
    version          INTEGER NOT NULL,
    created_at       INTEGER NOT NULL,
    updated_at       INTEGER NOT NULL,
    UNIQUE (kind, subject)
) STRICT;

CREATE INDEX ai_jobs_queue ON ai_jobs (status, created_at);
CREATE INDEX ai_jobs_household ON ai_jobs (household_id, created_at);

CREATE TABLE ai_usage (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    household_id    TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    job_id          TEXT    NOT NULL,
    provider        TEXT    NOT NULL,
    model           TEXT    NOT NULL,
    prompt_version  TEXT    NOT NULL,
    input_tokens    INTEGER NOT NULL,
    output_tokens   INTEGER NOT NULL,
    cost_microcents INTEGER NOT NULL,   -- millionths of a cent
    outcome         TEXT    NOT NULL,   -- ok, invalid, error
    created_at      INTEGER NOT NULL
) STRICT;

CREATE INDEX ai_usage_month ON ai_usage (household_id, created_at);
