-- SPDX-License-Identifier: MPL-2.0

-- Recipes kept on purpose out of the weekly votes: recipes to look up
-- (cakes, sauces, holiday dishes). Proposals, AI suggestions and
-- recurrence rules leave them out; owners and admins may still add one
-- to a vote by hand.
ALTER TABLE recipes ADD COLUMN in_votes INTEGER NOT NULL DEFAULT 1 CHECK (in_votes IN (0, 1));
