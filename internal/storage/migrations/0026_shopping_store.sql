-- SPDX-License-Identifier: MPL-2.0
-- Where to buy an item of a week's list (ADR 0019): a store and a product
-- note, set by the household or its AI app. They go with the list.
ALTER TABLE shopping_items ADD COLUMN store TEXT NOT NULL DEFAULT '';
ALTER TABLE shopping_items ADD COLUMN product_note TEXT NOT NULL DEFAULT '';
