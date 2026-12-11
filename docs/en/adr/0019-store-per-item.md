# ADR 0019: Where to buy: a store per shopping list item

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

Once a week, after the vote, a household wants its AI app to research where the items of the shopping list are cheapest and to get the list split by store for the shopping trip. The prices are needed on that day only; keeping a price database of stores and products is not wanted. The app can already read the list (`get_shopping_list`) but cannot write anything into it.

## Decision

- Every item of a week's shopping list gets two optional fields: **store** (free text, at most 40 characters, e.g. "ALDI Nord Lurup") and **product note** (free text, at most 120 characters, e.g. "ja! Basmatireis 1 kg, 1.99 €").
- They belong to that week's list only. Like the checked state they survive recomputations of the list and disappear with it; nothing is kept beyond the week.
- The shopping list in the PWA shows the items grouped by store as soon as one item has a store; items without one form a group of their own. Members can change or clear store and note of an item.
- AI apps set them with one MCP tool for the whole list, `assign_stores` (week, and per item ID store and note). It needs the new scope `shopping:write`, which also allows nothing else.
- The tool can be called again at any time, e.g. a day later with other offers: it overwrites store and note. Checked items stay unchanged, since they are already bought; the answer lists them as skipped.
- GoMnom does not compare prices, optimize or fetch websites. Which store is cheapest is the app's research; GoMnom stores the answer and shows it.

## Consequences

- One call per week turns the list into a shopping route; nothing to maintain afterwards.
- No new tables: two columns on shopping items. The household export includes them with the lists.
- Prices researched on the way can still be saved by the app as reference prices or, after the purchase, as observations (ADR 0018); that stays optional.

## Alternatives considered

- **Stores, products with EAN, store prices and a basket optimization in GoMnom:** rejected as too much for a weekly task; it would mean maintaining data the household does not want to keep.
- **A store per ingredient instead of per item:** rejected; the cheapest store changes with weekly offers.
