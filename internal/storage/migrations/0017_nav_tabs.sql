-- SPDX-License-Identifier: MPL-2.0
-- Main tabs each member chose to show, in their order (comma-separated
-- keys such as "shopping,vote,plan"). Empty means the default set.

ALTER TABLE users ADD COLUMN nav_tabs TEXT NOT NULL DEFAULT '';
