-- SPDX-License-Identifier: MPL-2.0
-- Allergies and personal ingredient exclusions belong to the account, not
-- to a membership (ADR 0012): they apply in every household of a person.
-- Existing allergies of all of a person's households are merged into the
-- account. memberships.allergens stays for older backups but is no longer
-- read or written.

ALTER TABLE users ADD COLUMN allergens TEXT NOT NULL DEFAULT '[]';            -- JSON array of allergen keys
ALTER TABLE users ADD COLUMN excluded_ingredients TEXT NOT NULL DEFAULT '[]'; -- JSON array of ingredient IDs

UPDATE users SET allergens = (
    SELECT json_group_array(value) FROM (
        SELECT DISTINCT j.value AS value
        FROM memberships m, json_each(m.allergens) j
        WHERE m.user_id = users.id
        ORDER BY j.value
    )
);
