-- SPDX-License-Identifier: MPL-2.0
-- Weekly planning cycles: proposals, votes, runoff picks and the stored
-- selection decisions. Transitions are compare-and-set updates on
-- cycles.status; a decision is unique per cycle, class and round, so a
-- retried finalization reads the stored result instead of drawing again.

CREATE TABLE cycles (
    id                TEXT    PRIMARY KEY,
    household_id      TEXT    NOT NULL REFERENCES households (id) ON DELETE CASCADE,
    week              TEXT    NOT NULL,          -- ISO week, e.g. 2026-W53
    status            TEXT    NOT NULL CHECK (status IN ('scheduled', 'generating', 'voting', 'runoff', 'finalizing',
                                                         'published', 'needs_attention', 'skipped', 'canceled')),
    generation_at     INTEGER NOT NULL,          -- timeline, fixed when the cycle is created
    voting_opens_at   INTEGER NOT NULL,
    voting_closes_at  INTEGER NOT NULL,
    finalization_at   INTEGER NOT NULL,
    runoff_closes_at  INTEGER,
    settings          TEXT    NOT NULL,          -- JSON: slots, rules, veto budget (snapshot)
    attention         TEXT    NOT NULL DEFAULT '', -- why the cycle needs attention
    fallback          TEXT    NOT NULL DEFAULT '', -- why a fallback decided
    closed_early      INTEGER NOT NULL DEFAULT 0 CHECK (closed_early IN (0, 1)),
    version           INTEGER NOT NULL,
    created_at        INTEGER NOT NULL,
    updated_at        INTEGER NOT NULL,
    UNIQUE (household_id, week)
) STRICT;

CREATE INDEX cycles_open ON cycles (status, household_id);

CREATE TABLE cycle_proposals (
    id             TEXT    PRIMARY KEY,
    cycle_id       TEXT    NOT NULL REFERENCES cycles (id) ON DELETE CASCADE,
    class          TEXT    NOT NULL CHECK (class IN ('single', 'batch')),
    recipe_id      TEXT    NOT NULL REFERENCES recipes (id),
    recipe_version INTEGER NOT NULL,
    source         TEXT    NOT NULL CHECK (source IN ('archive', 'recurring', 'agent', 'manual', 'replacement')),
    marked         INTEGER NOT NULL DEFAULT 0 CHECK (marked IN (0, 1)), -- recurring favorite (E18)
    position       INTEGER NOT NULL,
    removed_at     INTEGER,
    removed_by     TEXT,
    removed_reason TEXT    NOT NULL DEFAULT '',
    created_at     INTEGER NOT NULL,
    UNIQUE (cycle_id, class, recipe_id)
) STRICT;

CREATE INDEX cycle_proposals_recipe ON cycle_proposals (recipe_id);

CREATE TABLE cycle_ballots (
    cycle_id     TEXT    NOT NULL REFERENCES cycles (id) ON DELETE CASCADE,
    user_id      TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    round        INTEGER NOT NULL CHECK (round IN (1, 2)), -- 1 vote, 2 runoff
    submitted_at INTEGER,                                  -- "done" (E8)
    updated_at   INTEGER NOT NULL,
    PRIMARY KEY (cycle_id, user_id, round)
) STRICT, WITHOUT ROWID;

CREATE TABLE cycle_votes (
    cycle_id    TEXT    NOT NULL REFERENCES cycles (id) ON DELETE CASCADE,
    user_id     TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    proposal_id TEXT    NOT NULL REFERENCES cycle_proposals (id) ON DELETE CASCADE,
    vote        TEXT    NOT NULL CHECK (vote IN ('love', 'like', 'neutral', 'dislike', 'veto')),
    updated_at  INTEGER NOT NULL,
    PRIMARY KEY (cycle_id, user_id, proposal_id)
) STRICT, WITHOUT ROWID;

CREATE TABLE cycle_runoff_picks (
    cycle_id    TEXT    NOT NULL REFERENCES cycles (id) ON DELETE CASCADE,
    user_id     TEXT    NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    proposal_id TEXT    NOT NULL REFERENCES cycle_proposals (id) ON DELETE CASCADE,
    created_at  INTEGER NOT NULL,
    PRIMARY KEY (cycle_id, user_id, proposal_id)
) STRICT, WITHOUT ROWID;

CREATE TABLE selection_decisions (
    id         TEXT    PRIMARY KEY,
    cycle_id   TEXT    NOT NULL REFERENCES cycles (id) ON DELETE CASCADE,
    class      TEXT    NOT NULL CHECK (class IN ('single', 'batch')),
    round      INTEGER NOT NULL CHECK (round IN (1, 2, 3)), -- 3: admin override
    decision   TEXT    NOT NULL,   -- JSON of selection.Decision plus rules version
    created_at INTEGER NOT NULL,
    UNIQUE (cycle_id, class, round)
) STRICT;

-- Events for notifications (delivered in a later phase); written in the
-- same transaction as the change they announce.
CREATE TABLE outbox (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    household_id TEXT    NOT NULL,
    kind         TEXT    NOT NULL,
    payload      TEXT    NOT NULL,
    created_at   INTEGER NOT NULL,
    delivered_at INTEGER
) STRICT;

CREATE INDEX outbox_pending ON outbox (delivered_at, id);
