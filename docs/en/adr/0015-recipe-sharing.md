# ADR 0015: Sharing recipes by invitation

- **Status:** Accepted
- **Date:** 2026-12-08

## Context

Recipes belong to exactly one household, and only its members see them ([privacy](../privacy.md)). Anyone who wants to give a recipe to another household so far only has detours: the household export, retyping it, or a link to the original source. On instances shared by family and friends, "send me that recipe" is a common wish.

A shared recipe collection of all households, or a read view for maintainers (ADR 0014), would expose content without the households' involvement. Sharing should therefore be a deliberate act of a household for a single recipe, and the receiving household should get an independent copy, not access to the sharing household.

## Decision

### Flow

1. In household A, a person with the right creates a **recipe invitation** for a recipe and gets a link (`/share#gms_…`). The token sits in the URL fragment, like household invitations, so it never reaches server or proxy logs; the PWA sends it in the request body.
2. A signed-in person of the instance opens the link and sees a **preview** of the recipe.
3. They pick one of their households in which they may add recipes, and save. An **independent copy** is created there. Or they **decline**.
4. Either way the link **ends at once**, for everyone: it is single use.

No membership and no read access to household A comes with it. The invitation releases exactly this one recipe in exactly this version.

### What is shared

- **The version that was current when the invitation was created.** Later changes in A do not change the invitation; to share the new state, create a new invitation.
- Included are the content of the version (ingredients, steps, times, servings), tags and devices.
- The **source URL** of imported recipes is optional: a checkbox when sharing, on by default.
- **Not** included are private notes, ratings, favourites, cooking history, older versions and who created the recipe.

### The copy

- The copy is a **normal recipe in household B** with its own ID and its own version history, starting at version 1. From then on, changes in A and B do not affect the other side.
- In the database it refers to the original only through **`copied_from_recipe`** and **`copied_from_version`**. There is **no foreign key with cascade**: if A deletes the original or the whole household, the copy stays unchanged. B cannot resolve the reference, and it opens no channel back to A.
- New origin **`shared`**. The recipe page shows "Shared by *household name*". The name is stored as text when saving and does not change afterwards.
- **Ingredients:**
  - Global catalog ingredients stay as they are.
  - A's household-specific ingredients are matched by name to a suitable ingredient in B. If there is none, the line becomes an unmapped line that B completes, as after an import. No ingredients of A are created in B.
- In B the copy follows the same rules as any other recipe, in particular the hard rules for allergies and exclusions. There is no special treatment.

### Permissions

- **Sharing** is allowed to whoever may export the recipe (ADR 0011, `household:export`). One rule instead of two.
- **Revoking** is allowed to the person who created the invitation and to the household's owners and admins.
- **Accepting** is allowed to any signed-in person of the instance, for a household in which they may add recipes. Without sign-in the link only shows a prompt to sign in; there is no public read access for now.
- Accepting is also possible for another household of the same person.
- **Declining** is allowed to any signed-in person who has the link.
- A household that already has a copy of the shared version gets no second one (409, with a way to open the existing copy), and the sharing household itself cannot accept. The check uses only the target household's own `copied_from_*`.
- After accepting, the PWA switches to the target household and opens the copy; its version 1 carries the note "Shared by *household name*".

### Invitations

- **Single use**: saving a copy or declining ends the link immediately (410 afterwards). Valid for **14 days** by default (1, 7, 14 or 30), revocable until used. A target that is refused (the sharing household itself, or a household that already has a copy of this version) does not use the link up.
- If the recipe is deleted in A, the invitation becomes invalid. Copies already made stay.
- The token is stored only as a hash (prefix `gms_`), like the other tokens.
- For each invitation, A sees only its **status** (open, accepted, declined, revoked, expired) and when it ended, never which household or person accepted or declined. Otherwise the invitation would reveal something about B.
- Rate limit per person on creating and accepting.

### Data model and interfaces

- New table `recipe_shares`: ID, token hash, household, recipe, version, include source URL (yes/no), created by, created at, valid until, revoked at, accepted at, declined at.
- `recipes` gets `copied_from_recipe`, `copied_from_version` and `shared_by`. Because `origin` has a CHECK constraint, the migration rebuilds the table. Existing migrations stay unchanged.
- New endpoints in the OpenAPI specification (ADR 0003): list, create and revoke a recipe's invitations; preview by token; accept by token with a target household; decline by token.
- A's activity log records creating and revoking, B's records accepting.
- The household export contains A's invitations, without tokens.

## Consequences

- Households can give each other specific recipes without revealing anything beyond them. Each copy evolves independently.
- A link is enough to pass a recipe on. Anyone who has it and an account on the instance sees this one recipe. The sharing dialog and [privacy](../privacy.md) say so.
- There is no synchronisation: improvements in A only reach B through a new invitation. A later "the original has changed" feature is possible with `copied_from_*`, but needs its own decision, because it would open a channel back to A.
- New attack surface: tokens to guess, the preview as a read path, and accepting into other households. They need tests at every level and belong in every security review.
- The maintainer statistics (ADR 0014) count shared recipes only through the origin `shared`.
- [Roles](../roles.md) and [privacy](../privacy.md) describe the new permission and what becomes visible when sharing.
