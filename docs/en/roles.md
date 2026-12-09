# Roles and permissions

Every member of a household has one of three roles: owner, admin or member. The roles decide who may change the household's settings, steer the week and manage people; everyday use is open to everyone. Defined in [internal/household/household.go](../../internal/household/household.go), enforced in `internal/service`.

## Overview

|                                                                                                                                     | Owner                    | Admin                        | Member    |
| ----------------------------------------------------------------------------------------------------------------------------------- | :----------------------: | :--------------------------: | :-------: |
| **Everyday use:** vote, use meal plan and shopping list, check items off, mark as cooked, rate                                      | ✓                        | ✓                            | ✓         |
| **Own data:** absences, allergies, preferences, notifications, calendar feed                                                        | ✓                        | ✓                            | ✓         |
| **Kitchen:** create and edit recipes, URL import, own ingredients, prices, nutrition data, pantry                                   | ✓                        | ✓                            | ✓         |
| **Delete recipes** (ADR 0011)                                                                                                       | ✓                        | ✓                            | –         |
| **Household settings:** General, Nutrition target, Recommendations, Notifications, AI                                               | ✓                        | ✓                            | read only |
| **Steer the week:** add or remove proposals, cancel the vote, override winners, skip a week, retry a cycle, rearrange the meal plan | ✓                        | ✓                            | –         |
| **AI suggestions:** apply or dismiss a new plan order                                                                               | ✓                        | ✓                            | –         |
| **AI suggestions:** apply or dismiss ingredient mappings of a recipe                                                                | ✓                        | ✓                            | ✓         |
| **Recipe export** (`GET /recipes/export`, all recipes as JSON)                                                                      | ✓                        | ✓                            | ✓         |
| **Starter recipes** and **household data export**                                                                                   | ✓                        | ✓                            | –         |
| **Share recipes** with other households (ADR 0015)                                                                                  | ✓                        | ✓                            | –         |
| **Integrations:** service accounts and tokens                                                                                       | ✓                        | ✓                            | –         |
| **Connect AI apps** (ADR 0013): recipes                                                                                             | ✓                        | ✓                            | ✓         |
| **Connect AI apps:** AI jobs                                                                                                        | ✓                        | ✓                            | –         |
| **Activity log**                                                                                                                    | ✓                        | ✓                            | –         |
| **Invite**                                                                                                                          | any role                 | as member only               | –         |
| **Change roles, remove members**                                                                                                    | everyone                 | members only, only to member | –         |
| **See other members' e-mail addresses**                                                                                             | ✓                        | ✓                            | own only  |
| **Transfer ownership, delete the household**                                                                                        | ✓                        | –                            | –         |
| **Leave the household**                                                                                                             | if another owner remains | ✓                            | ✓         |

Internally the roles map to these permissions:

| Permission                                                                                | Owner | Admin | Member |
| ----------------------------------------------------------------------------------------- | :---: | :---: | :----: |
| `household:read`                                                                          | ✓     | ✓     | ✓      |
| `household:update` (settings, steering the week, plan order suggestions, starter recipes) | ✓     | ✓     | –      |
| `recipes:delete`                                                                          | ✓     | ✓     | –      |
| `household:export`                                                                        | ✓     | ✓     | –      |
| `members:manage`                                                                          | ✓     | ✓     | –      |
| `audit:read`                                                                              | ✓     | ✓     | –      |
| `tokens:manage`                                                                           | ✓     | ✓     | –      |
| `household:transfer`                                                                      | ✓     | –     | –      |
| `household:delete`                                                                        | ✓     | –     | –      |

## Rules worth knowing

- **Allergies and excluded ingredients** are health data. They belong to the account and apply in every household of the member ([ADR 0012](adr/0012-personal-ingredient-exclusions.md)). Only the member changes them, never an owner or admin. Others never see whose rule excludes a recipe.
- **Admins cannot promote anyone above member** and cannot change or remove other admins or owners; only an owner can.
- **The last owner** can neither leave nor be demoted; ownership has to be transferred first. Two owners per household avoid that bottleneck.
- **The kitchen belongs to everyone, deleting does not:** every member creates and edits recipes (each edit is a new version), but only owners and admins delete them, also recipes a member created ([ADR 0011](adr/0011-recipe-deletion-and-export-permission.md)). Deleting hides a recipe; its versions stay for earlier plans.
- **The household export** has its own permission, `household:export` (owners and admins), independent of changing settings. Sharing a recipe with another household follows the same permission ([ADR 0015](adr/0015-recipe-sharing.md)); every member may save a recipe shared by others into their household.
- **Service accounts** (tokens for agents and integrations) have no role but scopes such as `recipes:write` or `calendar:read`. They can never vote, manage members or change accounts. See [Integrations and API tokens](README.md#integrations-and-api-tokens).
- **Connected AI apps** (ChatGPT, Claude, …) act on behalf of the person who connected them, in one household, with the permissions confirmed then, and never beyond that person's role; job permissions need owner or admin. Everyone disconnects their own apps under *Account*, owners and admins any app of the household under *Integrations* ([ADR 0013](adr/0013-remote-mcp-endpoint.md)).
- **Operators** with access to the container use the CLI (`gomnom user …`, `gomnom household …`) outside of any role. See [CLI](README.md#cli).

## Typical setups

- **Family:** both adults owner, children member.
- **Shared flat or larger group:** one owner, the people who plan with them admin, everyone else member.
- **Helping someone set up:** create the household, invite the responsible person as owner, then leave it, so you keep no access to their data. In emergencies the operator CLI helps without membership (`gomnom user set-password`, `gomnom user reset-2fa`, `gomnom user disable`, `gomnom household delete`).
- **Second factor:** the operator can require an authenticator app for owners and admins or for everyone (`GOMNOM_REQUIRE_2FA`, [ADR 0016](adr/0016-two-factor-authentication.md)). Households cannot set this themselves, because an account can belong to several of them.

[Index](README.md) · [Deutsch](../de/roles.md)
