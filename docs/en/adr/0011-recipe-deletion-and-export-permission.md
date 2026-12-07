# ADR 0011: Deleting recipes and exporting the household

- **Status:** Accepted
- **Date:** 2026-12-07

## Context

Two permissions grew by accident rather than by decision (see [roles](../roles.md)):

- **Deleting recipes** only needs membership (`household:read`). Every member, children included, can delete any recipe of the household. Deleting hides the recipe and keeps its versions for earlier plans, but it disappears from the archive, from proposals and from everyone's favorites.
- **Exporting the household data** is tied to `household:update`, the permission for changing settings. Whoever may change settings may export, and the two cannot be separated, although an export is about handing data out, not about configuration.

## Decision

- **Members may no longer delete recipes.** Deleting needs the new permission `recipes:delete`, granted to owners and admins. This also applies to recipes a member created. Members keep creating and editing recipes; every edit is a new version, so nothing is lost.
- **Exporting the household gets its own permission `household:export`**, granted to owners and admins. It no longer depends on `household:update`.
- Service accounts are unchanged: their scope `recipes:write` still covers deleting, since only owners and admins create tokens.
- The PWA shows the delete button and the household export only to roles that have the permission; the API answers `403` otherwise.

## Consequences

- An accidental or careless delete by a member is no longer possible; a member who wants a recipe gone asks an owner or admin.
- The export can later be narrowed (for example to owners only) without touching who may change settings.
- Existing data and migrations are unaffected; roles are not stored per permission, only the mapping in `internal/household` changes.
- [roles.md](../roles.md) and its German version are updated with the implementation.
