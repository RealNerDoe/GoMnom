# ADR 0019: Stores, products and an optimized shopping basket

- **Status:** Proposed
- **Date:** 2026-12-11

## Context

Since ADR 0018 an AI app can read the shopping list of a week and record prices: observed ones (what the household paid) and one reference price per ingredient. Households want more:

- **Recurring products:** every week the app asks again which rice was meant. A household buys the same products again and again (brand, package size, EAN).
- **Several stores:** prices differ between the stores near the household, and offers change weekly. One reference price per ingredient cannot say "1.99 € at ALDI, 2.49 € at REWE".
- **Where to buy what:** the cheapest basket is rarely "everything at the cheapest store per item": every extra store costs time. An AI app can research prices, but the sum, the package rounding and the trade-off should be deterministic and checkable, not a language model's arithmetic.

GoMnom has no notion of a store or a product today. Observations carry a free-text `store`, reference prices a free-text `region`.

## Decision

### Stores

- A household keeps a short list of **stores** (at most 10): name, chain (free text, e.g. REWE), optional address or link, and whether it is active. Any member may maintain them; they belong to the household like prices.
- Price observations and store prices refer to a store of the list; the free-text `store` of observations stays for purchases elsewhere.

### Products

- A household keeps **products**: a concrete article with name, brand, package (amount and unit, as the catalog's packages), optional EAN (GTIN-8/13, checked digit) and optional link per store.
- A product belongs to exactly one ingredient of the catalog (built-in or the household's own). An ingredient may have several products; one can be marked as **preferred**.
- Products are the household's own data, never shared between households and never an instance-wide product database.

### Store prices

- A **store price** is the price of a product at a store: amount in the household's currency (smallest unit), kind `regular` or `offer`, valid from/until (offers end), source and reference (link, leaflet), and who entered it (member or AI app, as in ADR 0018).
- Store prices are researched prices, like reference prices: they never enter the history of observations. Recording a purchase of a product at a store creates an observation as before.
- An expired offer is ignored; a regular price follows the age rules of ADR 0018 (current, outdated, then unused).
- The reference price per ingredient stays the fallback for ingredients without products or store prices.

### Optimized basket

- For a week's shopping list GoMnom computes a **basket**: for every item to buy, which product at which store, how many packages, and the cost; grouped by store, with the total and the items without any price.
- **Trade-off:** a household setting "an extra store must save at least X" (default 3.00 €, in the household's currency) and "at most N stores" (default 3). GoMnom compares the best basket for every set of active stores up to N (at most 10 stores, so at most 175 sets for N = 3) and picks the cheapest one after adding X for every store beyond the first. Ties go to fewer stores.
- Package rounding uses the shopping list's needed amounts: 700 g with packages of 500 g means two packages. Leftovers are not credited.
- The basket is computed on request and not stored; it changes with every price.
- The PWA shows the basket on the shopping page as an alternative view, grouped by store. Checking items off works as in the normal list.

### AI apps

- New scope `stores:write` for stores, products and store prices, so an app can research without being able to record purchases (`prices:write`) and vice versa.
- New MCP tools: `list_stores`, `list_products` (with store prices), `set_product` (create or update, with EAN), `set_store_price`, and `get_basket` (the optimized basket of a week, read-only with `shopping:read`).
- The app researches and maps products; GoMnom stores, validates and computes. Every write is audited with old and new values, as in ADR 0018.
- GoMnom itself never fetches store websites. Where the prices come from (store sites, leaflets, comparison portals) is the app's and the household's choice and responsibility; the terms of use of those sites apply to them.

## Consequences

- Recurring purchases need no questions: the preferred product of an ingredient answers "which rice".
- The cost estimate of recipes and plans can use store prices of the preferred product before the reference price.
- New tables (stores, products, store prices) and household settings; the household export includes them.
- More data per household to maintain; without stores and products everything works as before.
- Offers are short-lived: the app has to refresh them weekly, ideally after the vote. GoMnom does not schedule that.

## Alternatives considered

- **Product database for the whole instance** (shared EANs and prices): rejected for the same reasons as instance reference prices in ADR 0018: prices depend on region and store, and shared data would need moderation and licenses.
- **Let the AI app compute the basket:** rejected; sums and package rounding must be exact and reproducible, and the result should be the same in the PWA and in every app.
- **Exact optimization over all store combinations without limits:** unnecessary; with at most 10 stores and at most N of them the search is small and exact.
- **Fetching prices in GoMnom (crawler):** rejected; terms of use, changing page structures and rate limits make it fragile, and it would put the operator in charge of other sites' data.
