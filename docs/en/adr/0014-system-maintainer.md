# ADR 0014: System maintainer on a separate port

- **Status:** Accepted
- **Date:** 2026-12-08

## Context

Operators manage an instance only through the CLI inside the container (`gomnom user …`, `gomnom household …`, see [roles](../roles.md)). That is enough for one family, but not for an instance with many households:

- Every question ("Who is in which household?", "Is this account disabled?") needs shell access to the server.
- `user list` and `household list` only show counts, not who has which role in which household.
- There is no overview of storage, AI usage, failed jobs or the state of push and e-mail.

At the same time GoMnom promises that only members see a household's data ([privacy](../privacy.md)), and the operator stands outside all household roles. An admin interface must not weaken that promise and must not become a new way to gain elevated rights through the household interface.

## Decision

### Separate service, separate port

- The maintainer area is a **separate HTTP server in the same process** with its own listener: `GOMNOM_MAINTAINER_LISTEN_ADDR`, for example `:8081` inside the container. **Without a value it is off**; that is the default.
- GoMnom refuses to start if the address equals `GOMNOM_LISTEN_ADDR` or `GOMNOM_METRICS_LISTEN_ADDR`. The separate metrics listener is the model.
- The two servers **share no routes**: the maintainer listener serves neither the PWA nor `/api/v1`, `/mcp` or `/oauth/`, and the normal listener knows no maintainer paths. Only the service layer is shared, and only through dedicated, narrowly cut functions (`service.Maintainer…`).
- The recommendation is to keep the port **non-public**: the Compose example publishes it on `127.0.0.1` only, reachable through an SSH tunnel, a VPN or the home network. Whoever publishes it through a reverse proxy uses a separate host name and restricts source addresses; the docs describe both.

### Separate identities

- Maintainers are **not household accounts**. They live in their own table `maintainers` with no link to `users` and sign in only on the maintainer port.
- They are created, listed, removed and reset **only through the CLI**: `gomnom maintainer create|list|remove|reset --name …`. There is no way to create a maintainer or promote an account through a web interface.
- Sign-in with **password (Argon2id) and TOTP, both required**. TOTP rather than passkeys, because the port is often reached over `http://` in the home network, where WebAuthn is unavailable. Passkeys can be added later. TOTP verification is the same as for accounts (ADR 0016).
- Rate limit and lockout after repeated failures, per name and per address.

### Sessions and browser protection

- Own session table, own cookie `gomnom_maintainer` (`HttpOnly`, `SameSite=Strict`, `Secure` with https). Idle timeout 30 minutes, at most 8 hours.
- Cookies are not separated by port: the browser sends the PWA's cookies to the maintainer port and vice versa. Therefore **each server ignores the other's cookies**; PWA sessions never count on the maintainer port, and maintainer sessions never count in the PWA.
- Pages on the same host with a different port are the same site for `SameSite`. Every form therefore carries a **CSRF token**, and every changing request needs an `Origin` that matches the maintainer address exactly.
- Strict Content Security Policy (`default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'`).

### Interface

- **Server-rendered pages** (`html/template`) with forms, without JavaScript and without the PWA bundle. Less code and no shared attack surface with the PWA.
- The pages are not part of the OpenAPI specification (ADR 0003): they have no external clients, and a JSON API would be additional surface without benefit. If a machine interface is needed later, it gets its own specification.
- Bilingual (German, English) by browser language.

### What maintainers see and do

- **Accounts:** e-mail, name, state, created, last sign-in, households with role. Disable and enable.
- **Households:** name, members with role, number of recipes, created, last activity, AI usage in the current month. Delete with confirmation by the exact name, as in the CLI.
- **Instance:** version, database size, state of SMTP and Web Push, open and failed AI jobs, connected AI apps (count per app, without content).
- **Recipe statistics**, only as numbers across all households: count, most common tags, most common import domains, origin (manual, import, agent, shared). **A value is shown only when at least five households contribute to it**; smaller groups are combined as "other".

### What maintainers deliberately cannot do

- **No content** of households: no recipes, plans, votes, shopping lists, ratings, allergies, exclusions or notes.
- **No signing in as** a person (impersonation) and no access to sessions or tokens.
- **No assigning or changing household roles**, and no changing e-mail addresses.
- **No setting passwords.** That stays with `gomnom user set-password` in the CLI; a person with a passkey or recovery codes helps themselves.

### Log and notification

- Every sign-in and every action is recorded in a separate **maintainer log** (table `maintainer_audit`): who, what, when, from which address. The maintainer interface shows it; it cannot be edited.
- When an account is disabled or enabled or a household is deleted, the people affected get an e-mail (if SMTP is set up), and the action appears in their activity log as "by the instance administration".
- The HTTP metrics carry a separate route `maintainer`, without paths containing IDs.

### Alternatives considered

- **A flag on a normal account, administration in the PWA:** rejected. Any weakness in the PWA, in sessions or in the role check would lead straight to instance rights.
- **A separate process or binary:** rejected. SQLite allows only one writer per file (ADR 0002), and a second container doubles operations and updates. A separate listener in the same process separates network access just as well.
- **JSON API with its own Vue interface:** rejected, because it means more code and a larger attack surface with no gain for a handful of users.

## Consequences

- Instances with many households can be looked after without a shell. Small instances change nothing; without `GOMNOM_MAINTAINER_LISTEN_ADDR` the area does not exist.
- New attack surface: TOTP sign-in, sessions, CSRF, cookie separation and the permission boundary of the maintainer functions. They need their own tests (service, HTTP, one E2E flow) and belong in every future security review, in particular proof that no route of the normal listener reaches maintainer functions and vice versa.
- A new migration for `maintainers`, maintainer sessions and `maintainer_audit`. Existing tables do not change.
- The container image and the Compose example get the extra port, published on `127.0.0.1` only by default.
- [Roles](../roles.md), [privacy](../privacy.md) and [operations](../operations.md) describe the new role, what it sees and how to secure the port.
- The small CLI addition `gomnom user list --households` (accounts with households and roles) is independent and can come first.
