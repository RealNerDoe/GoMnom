# ADR 0018: Provenance of nutrition data, reference prices and catalog maintenance by AI apps

- **Status:** Proposed
- **Date:** 2026-12-11

## Context

GoMnom estimates nutrition and cost per recipe, serving and week. Both depend on data per ingredient:

- **Nutrition values** per 100 g come from the operator (`gomnom nutrition import`) for built-in ingredients, or from the household, whose values win. They carry a source, a reference and a date, but not whether a value is official, from a product label or an estimate.
- **Prices** are observations of a household: what it paid, where and when, with history. Without an observation the cost is unknown. Amounts are euro cents; the API already returns `currency: "EUR"`.

Many households have gaps in both. AI apps connected through MCP (ADR 0013) could fill them, but today they can only search ingredients. Two risks stand in the way: an AI may present guessed values as facts, and guessed prices stored as observations would falsify the price history.

## Decision

### Nutrition values: basis and author

- Every nutrition value set gets a **basis**: `official` (a food composition database such as USDA FoodData Central), `manufacturer` (the label of a specific product) or `estimated` (an average without a checkable source).
- The basis is separate from **who entered** the values: the operator's import, a member, or an AI app (by its name). Both are stored and shown, for example "official according to the AI app *Assistant*, source FDC 170000". A basis claimed by an AI app is shown as such a claim; `official` and `manufacturer` require a source reference.
- New nutrient **saturated fat** (`saturatedFat`, g per 100 g). Energy in kJ is computed from kcal (× 4.184), not stored.
- The operator import sets the basis with `--basis` (default `official`).

### Prices: observations and reference prices

- **Price observations** stay what they are: a real purchase with date, store and source. AI apps may only record them with the separate scope `prices:write` (for example from a receipt).
- New **reference prices**: per household and ingredient one current value, researched or estimated, with basis (`researched` or `estimated`), source, reference, date and author. They never appear in the price history; replacing one is recorded in the activity log with the old and the new value.
- Reference prices exist **only per household, never for the whole instance**. Each household decides itself where its prices come from, for example from its own AI app that uses other services.
- **Cost calculation** per ingredient line: the household's newest observation if it is younger than the household's limit, otherwise the reference price, otherwise unknown. The limit is a household setting, **12 months** by default (1 to 60).
- The cost view shows how the total is made up: from observations, from reference prices, unknown. For example "5,42 € · 3,80 € from observed prices, 1,62 € from reference prices; 70 % observed".

### Currency per household

- Each household sets its **currency** (ISO 4217 code, default `EUR`). All amounts are integers in the **smallest unit** of that currency (cents for EUR); the number of decimals comes from ISO 4217 (2 for EUR, 0 for JPY).
- Prices and reference prices store the currency they were entered in. GoMnom does **not convert**: after a change of currency, values in the old currency are ignored in calculations and marked in the interface.
- The API names amounts neutrally: `priceCents` becomes `priceMinor` with `currency` next to it. This is a breaking change of the API before 1.0.0, documented in the release notes.
- AI budgets of the instance (`GOMNOM_AI_PRICE_*`) stay in euro cents; they concern the operator, not the household.

### Permissions for AI apps

- New scopes, off unless granted when connecting (ADR 0013) or for a service account:
  - `nutrition:write`: set and remove the household's nutrition values.
  - `prices:write`: record and remove price observations.
  - `prices:estimate`: set and remove reference prices.
- Reading stays with `recipes:read`; there are no separate read scopes, so existing connections keep what they can do.
- No switches per MCP tool: tools follow the scopes, `tools/list` shows only allowed tools, and every call is checked again on the server.
- Members keep their rights in the PWA; every member may maintain nutrition values and prices of their household, as before.

### MCP tools

| Tool                       | Scope             | Purpose                                                                                                                                        |
| -------------------------- | ----------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| `list_ingredients`         | `recipes:read`    | Ingredients of the household with paging and filters: missing nutrition values, no price, observation older than the limit, no reference price |
| `get_ingredient_data`      | `recipes:read`    | Nutrition values with basis, source and author; observations; reference price                                                                  |
| `set_ingredient_nutrition` | `nutrition:write` | Set the household's values (only the given nutrients change); basis required, source reference for `official` and `manufacturer`               |
| `add_price_observation`    | `prices:write`    | Record a purchase with date, store and source                                                                                                  |
| `set_reference_price`      | `prices:estimate` | Set or replace the reference price                                                                                                             |

- Limits per connection: at most 500 writes per day; above that `429`.
- Every write is recorded in the activity log with the connection, the old and the new values.

### Interface

- Ingredient page: nutrition values with basis, source (as link when it is a known database) and author; observations and reference price separately.
- Recipe and week: cost with the split by origin and the share of observed prices.
- Household settings: currency and the age limit for observations.

## Consequences

- Gaps in nutrition values and prices can be filled by a household's own AI app, transparently and without falsifying observed data.
- Estimated values are always recognizable; claims of an AI app are shown as claims.
- Migration: nutrition values get `basis` (existing ones: `official` for the operator import, `estimated` for household values without a reference) and `saturated_fat_g`; prices get `currency` (`EUR`); new table for reference prices; households get currency and age limit.
- Breaking API change (`priceMinor`) before 1.0.0; the PWA, the MCP adapter and the docs change with it.
- New attack surface: write tools for AI apps. Limits, audit with old and new values, and tests at every level; part of the security review before 1.0.0.
- Target: 1.0.0, with a further release candidate and a review of the new parts before it.

## Alternatives considered

- **Reference prices for the whole instance:** rejected. Prices depend on region and store; each household decides on its own sources.
- **Estimated prices as observations:** rejected; they would falsify the price history and the share of observed prices.
- **Separate read scopes (`nutrition:read`, `prices:read`):** rejected; existing connections would lose access, and cost and nutrition are visible on every recipe anyway.
- **A switch per MCP tool:** rejected in favour of scopes, which apply to the REST API as well.
- **Filling built-in ingredients by AI app per household:** rejected for built-ins; their values come once from the operator's import of official data.
