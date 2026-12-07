# Roles and permissions

Every member of a household has one of three roles: owner, admin or member. The roles decide who may change the household's settings, steer the week and manage people; everyday use is open to everyone. Defined in [internal/household/household.go](../../internal/household/household.go), enforced in `internal/service`.

## Overview

|                                                                                                                                     | Owner                    | Admin                        | Member    |
| ----------------------------------------------------------------------------------------------------------------------------------- | :----------------------: | :--------------------------: | :-------: |
| **Everyday use:** vote, use meal plan and shopping list, check items off, mark as cooked, rate                                      | ✓                        | ✓                            | ✓         |
| **Own data:** absences, allergies, preferences, notifications, calendar feed                                                        | ✓                        | ✓                            | ✓         |
| **Kitchen:** create, edit and delete recipes, URL import, own ingredients, prices, nutrition data, pantry                           | ✓                        | ✓                            | ✓         |
| **Household settings:** General, Nutrition target, Recommendations, Notifications, AI                                               | ✓                        | ✓                            | read only |
| **Steer the week:** add or remove proposals, cancel the vote, override winners, skip a week, retry a cycle, rearrange the meal plan | ✓                        | ✓                            | –         |
| **AI suggestions:** apply or dismiss                                                                                                | ✓                        | ✓                            | –         |
| **Starter recipes** and **household data export**                                                                                   | ✓                        | ✓                            | –         |
| **Integrations:** service accounts and tokens                                                                                       | ✓                        | ✓                            | –         |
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
| `household:update` (settings, steering the week, AI suggestions, export, starter recipes) | ✓     | ✓     | –      |
| `members:manage`                                                                          | ✓     | ✓     | –      |
| `audit:read`                                                                              | ✓     | ✓     | –      |
| `tokens:manage`                                                                           | ✓     | ✓     | –      |
| `household:transfer`                                                                      | ✓     | –     | –      |
| `household:delete`                                                                        | ✓     | –     | –      |

## Rules worth knowing

- **Allergies** are health data. Only the member changes their own, never an owner or admin. Others never see whose allergy excludes a recipe.
- **Admins cannot promote anyone above member** and cannot change or remove other admins or owners; only an owner can.
- **The last owner** can neither leave nor be demoted; ownership has to be transferred first. Two owners per household avoid that bottleneck.
- **The kitchen belongs to everyone:** every member may edit and delete recipes. Deleting hides a recipe; its versions stay for earlier plans.
- **Service accounts** (tokens for agents and integrations) have no role but scopes such as `recipes:write` or `calendar:read`. They can never vote, manage members or change accounts. See [Integrations and API tokens](README.md#integrations-and-api-tokens).
- **Operators** with access to the container use the CLI (`gomnom user …`, `gomnom household …`) outside of any role. See [CLI](README.md#cli).

## Typical setups

- **Family:** both adults owner, children member.
- **Shared flat or larger group:** one owner, the people who plan with them admin, everyone else member.
- **Helping someone set up:** create the household, invite the responsible person as owner, then leave it, so you keep no access to their data. In emergencies the operator CLI helps without membership (`gomnom user set-password`, `gomnom user disable`, `gomnom household delete`).

[Index](README.md) · [Deutsch](../de/roles.md)
