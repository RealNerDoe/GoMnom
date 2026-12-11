-- SPDX-License-Identifier: MPL-2.0
-- Digest of the nutrition data bundled with GoMnom (seed/nutrition.csv), so
-- it is only rewritten when it changed.
ALTER TABLE catalog_state ADD COLUMN nutrition_digest TEXT NOT NULL DEFAULT '';
