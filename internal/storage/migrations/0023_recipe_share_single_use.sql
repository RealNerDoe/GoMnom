-- SPDX-License-Identifier: MPL-2.0
-- Recipe links are single use (ADR 0015): accepting or declining ends a
-- link at once. The sharing household sees the outcome, never who.
ALTER TABLE recipe_shares ADD COLUMN accepted_at INTEGER;
ALTER TABLE recipe_shares ADD COLUMN declined_at INTEGER;
-- Links used before this change count as accepted.
UPDATE recipe_shares SET accepted_at = created_at WHERE accepted_count > 0;
ALTER TABLE recipe_shares DROP COLUMN accepted_count;
