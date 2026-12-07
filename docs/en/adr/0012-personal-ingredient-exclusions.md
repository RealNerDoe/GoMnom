# ADR 0012: Personal ingredient exclusions

- **Status:** Accepted
- **Date:** 2026-12-07

## Context

Members state their allergies as one of the 14 allergens that must be labelled in the EU (Regulation 1169/2011, Annex II). Many real intolerances are not on that list: stone fruit (often a cross-allergy to birch pollen), nightshades, kiwi, fructose, histamine. A dislike in *Preferences* only nudges the suggestions; it does not keep a dish out of the vote.

Adding categories one by one (first stone fruit, then the next) would mean tagging the catalog for each of them and still never cover everyone. Allergens only work through tags on catalog ingredients anyway.

## Decision

- Every member can exclude **individual catalog ingredients** as a hard rule, next to their allergens, on the same page (*Allergies and intolerances* in the user menu). Example: cherries, peaches, apricots and plums for a stone fruit allergy.
- The exclusions behave like allergens:
  - They belong to the **account** and apply in every household of the member. The same now holds for the allergens, which used to be stored per membership: a person has one set of hard rules, wherever they eat.
  - They are **private**: only the member sees and changes them; nobody else, not even owners and admins. Others only see that a recipe is excluded, never by whom.
  - They are **hard rules** for the archive selection, AI generation and accepted AI results: a recipe with an excluded ingredient is never proposed. As with allergens, a recipe with lines that are not mapped to the catalog is left out while any member has exclusions, because it cannot be checked.
  - The AI receives the union of all members' excluded ingredient IDs, without names.
  - They are part of the member's data export and are deleted with the account.
- At most 50 excluded ingredients per member. Built-in ingredients and the own ingredients of the member's households can be excluded; an own ingredient only matters in its household.
- The 14 EU allergens stay as they are. No further allergen categories are added.
- Storage: migration 0019 adds allergens and excluded ingredients to the account and merges each person's allergens of all their households into it, so nothing is lost (applied migrations never change, ADR 0002). The old per-membership column is no longer read.
- API: `GET`/`PUT /api/v1/me/diet`; setting allergens through the member endpoint keeps working and also changes the account.

## Consequences

- Any intolerance can be expressed without anyone maintaining new categories in the catalog.
- Members pick the ingredients themselves. A later quick pick ("stone fruit: cherry, peach, apricot, plum, …") can make that easier without changing the rule.
- Each exclusion narrows the archive; with many exclusions or unmapped recipes the vote may get fewer proposals. The existing handling of too few proposals (fill-up, needs attention) applies.
- [roles.md](../roles.md), [privacy.md](../privacy.md) and the AI section of the documentation are updated with the implementation.
