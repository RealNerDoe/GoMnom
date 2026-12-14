-- SPDX-License-Identifier: MPL-2.0
-- Vegan, vegetarian and pescatarian are levels of one diet: every vegan
-- dish is vegetarian, every vegetarian dish pescatarian. A profile keeps
-- only the strictest level it had; that is the rule the vote applied
-- anyway. Gluten- and lactose-free stay as they are.
UPDATE households
SET profile = json_set(profile, '$.dietTags', json((
      SELECT COALESCE(json_group_array(value), '[]') FROM (
        SELECT d.value FROM json_each(households.profile, '$.dietTags') d
        WHERE NOT (d.value IN ('vegetarian', 'pescatarian')
                   AND EXISTS (SELECT 1 FROM json_each(households.profile, '$.dietTags') x WHERE x.value = 'vegan'))
          AND NOT (d.value = 'pescatarian'
                   AND EXISTS (SELECT 1 FROM json_each(households.profile, '$.dietTags') x WHERE x.value = 'vegetarian'))
        ORDER BY d.value)))),
    version = version + 1
WHERE (SELECT count(*) FROM json_each(profile, '$.dietTags')
       WHERE value IN ('vegan', 'vegetarian', 'pescatarian')) > 1;
