-- SPDX-License-Identifier: MPL-2.0
-- A list can be marked stale so that it is computed again the next time it
-- is read, keeping checked and manual items. Release 1.0.0-rc17 stopped
-- counting cooked dishes as a need; lists computed before still show
-- their ingredients as to buy, so all lists are computed again.
ALTER TABLE shopping_lists ADD COLUMN stale INTEGER NOT NULL DEFAULT 0 CHECK (stale IN (0, 1));
UPDATE shopping_lists SET stale = 1;
