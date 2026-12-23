# GoMnom documentation

GoMnom is a self-hosted service for collaborative meal planning. A single Go binary serves the REST API, the PWA and runs the scheduler; data lives in one SQLite file.

**Contents:** [Architecture](#architecture) · [Configuration](#configuration) · [Running with Docker Compose](#running-with-docker-compose) · [CLI](#cli) · [Sign-in](#sign-in) · [Integrations](#integrations-and-api-tokens) · [Backup and restore](#backup-and-restore) · [API](#api) · [Development](#development) · [Decisions](#architecture-decisions)

**More:** [Getting started](getting-started.md) (tour with screenshots) · [Quick start](quickstart.md) (try it locally) · [Operations](operations.md) (installation, proxy, Raspberry Pi, monitoring, backups, upgrades, load test) · [Example .env](dotenv.md) · [FAQ](faq.md) · [Privacy](privacy.md) · [Accessibility](accessibility.md)

## Architecture

```text
PWA (Vue 3) ──┐
Local agent ──┼──> REST API /api/v1 ──> application core ──> SQLite (WAL)
Third party ──┘          │                    │
                         │                    └──> outbox ──> Web Push / e-mail
                 health, metrics        scheduler (deadlines)
```

- **One process, one file.** A modular Go monolith; SQLite with a single-connection writer pool and a query-only reader pool (ADR 0002). A file lock prevents two processes from using the same database.
- **API-first.** `api/openapi.yaml` is the binding contract. Server code (Go) and client types (TypeScript) are generated from it; CI fails on drift (ADR 0003).
- **PWA embedded.** The Vite build is compiled into the binary. With `GOMNOM_UI_ENABLED=false` no UI route exists at all (headless mode).
- **AI is a worker, not an authority.** Recipe generation runs as leased jobs that a local agent (Claude Code skill) or a configured provider completes; results are validated like any untrusted input.

Phase-by-phase progress: [implementation-status.md](../implementation-status.md).

## Configuration

Configuration comes from environment variables. An optional dotenv file (`GOMNOM_ENV_FILE`, default `.env`) is read as well; the real environment wins. Every key also accepts `<KEY>_FILE` with a path to a file containing the value, for secrets. Invalid values stop the start with a message naming the key; unknown `GOMNOM_*` keys are logged as warnings, except the ones Docker Compose reads from the same `.env` (`GOMNOM_IMAGE`, `GOMNOM_DOMAIN`, `GOMNOM_HOST_PORT`, `GOMNOM_UID`, `GOMNOM_GID`).

A complete, commented `.env` with every key and the changes per version: [Example .env](dotenv.md).

Household settings (schedules, devices, diets, notification targets) are stored in the database and edited in the PWA, not here.

| Variable                             | Default                                           | Description                                                                                                                                                                                                                                                                                                   |
| ------------------------------------ | ------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `GOMNOM_LISTEN_ADDR`                 | `:8080`                                           | HTTP listen address.                                                                                                                                                                                                                                                                                          |
| `GOMNOM_PUBLIC_BASE_URL`             | –                                                 | Public URL, used for links in notifications and e-mails (required for confirmation and invitation mails) and as the passkey relying party. Absolute `http(s)` URL without query.                                                                                                                              |
| `GOMNOM_UI_ENABLED`                  | `true`                                            | Serve the PWA. `false` removes all UI routes (manifest, service worker, assets, SPA fallback); API, health and scheduler keep running. Not a security boundary.                                                                                                                                               |
| `GOMNOM_DB_PATH`                     | `data/gomnom.db` (`/data/gomnom.db` in the image) | SQLite database file.                                                                                                                                                                                                                                                                                         |
| `GOMNOM_BACKUP_DIR`                  | `<db dir>/backups`                                | Target of automatic backups before migrations.                                                                                                                                                                                                                                                                |
| `GOMNOM_DEFAULT_TIMEZONE`            | `Europe/Berlin`                                   | IANA time zone for new households.                                                                                                                                                                                                                                                                            |
| `GOMNOM_AI_MODE`                     | `external_agent`                                  | `disabled`, `external_agent` or `internal_provider`.                                                                                                                                                                                                                                                          |
| `GOMNOM_NOTIFICATIONS_ENABLED`       | `true`                                            | Global switch for outgoing notifications.                                                                                                                                                                                                                                                                     |
| `GOMNOM_LOG_LEVEL`                   | `info`                                            | `debug`, `info`, `warn`, `error`.                                                                                                                                                                                                                                                                             |
| `GOMNOM_LOG_FORMAT`                  | `json`                                            | `json` or `text`.                                                                                                                                                                                                                                                                                             |
| `GOMNOM_TRUSTED_PROXIES`             | –                                                 | Comma-separated IPs/CIDRs of reverse proxies whose `X-Forwarded-For`/`-Proto` are trusted. Without it, the direct peer address is used.                                                                                                                                                                       |
| `GOMNOM_METRICS_LISTEN_ADDR`         | –                                                 | Separate listener for Prometheus `/metrics`; empty disables it. Never expose it publicly.                                                                                                                                                                                                                     |
| `GOMNOM_SHUTDOWN_TIMEOUT`            | `20s`                                             | Grace period for in-flight requests on shutdown.                                                                                                                                                                                                                                                              |
| `GOMNOM_OIDC_ISSUER_URL`             | –                                                 | OpenID Connect issuer (e.g. `https://id.example.org`); empty disables OIDC. `https` required except for localhost.                                                                                                                                                                                            |
| `GOMNOM_OIDC_CLIENT_ID`              | –                                                 | Client ID registered at the provider (required with an issuer).                                                                                                                                                                                                                                               |
| `GOMNOM_OIDC_CLIENT_SECRET`          | –                                                 | Client secret; prefer `GOMNOM_OIDC_CLIENT_SECRET_FILE`. Empty for public clients (PKCE only).                                                                                                                                                                                                                 |
| `GOMNOM_OIDC_DISPLAY_NAME`           | `Single sign-on`                                  | Label of the sign-in button, e.g. `Pocket ID`.                                                                                                                                                                                                                                                                |
| `GOMNOM_OIDC_SCOPES`                 | `openid email profile`                            | Requested scopes (`openid` is always included).                                                                                                                                                                                                                                                               |
| `GOMNOM_URL_IMPORT_ENABLED`          | `true`                                            | Allow importing recipes from web pages.                                                                                                                                                                                                                                                                       |
| `GOMNOM_URL_IMPORT_ALLOWED_NETWORKS` | empty                                             | Comma-separated CIDRs that URL imports may reach although they are not public, e.g. `192.168.1.20/32` for a recipe server in the LAN. All other private, loopback and link-local addresses are always blocked.                                                                                                |
| `GOMNOM_URL_IMPORT_BURST`            | `30`                                              | URL imports per household in a row (e.g. to fill the archive).                                                                                                                                                                                                                                                |
| `GOMNOM_URL_IMPORT_INTERVAL`         | `10s`                                             | After the burst, one more URL import per household every interval. Keeps GoMnom from flooding recipe sites; sites may still slow down or refuse many requests themselves.                                                                                                                                     |
| `GOMNOM_AI_PROVIDER`                 | `openai`                                          | Direct provider in `internal_provider` mode: `openai` (any OpenAI-compatible server such as Ollama, llama.cpp, vLLM) or `anthropic`.                                                                                                                                                                          |
| `GOMNOM_AI_BASE_URL`                 | –                                                 | Provider endpoint, e.g. `http://ollama:11434/v1`; empty for the provider's public API.                                                                                                                                                                                                                        |
| `GOMNOM_AI_API_KEY`                  | –                                                 | Provider key; prefer `GOMNOM_AI_API_KEY_FILE`. Not needed for a local server.                                                                                                                                                                                                                                 |
| `GOMNOM_AI_MODEL`                    | – (`claude-opus-5-5` for `anthropic`)             | Model name; required for `openai` in `internal_provider` mode.                                                                                                                                                                                                                                                |
| `GOMNOM_AI_TIMEOUT`                  | `90s`                                             | Timeout per provider request.                                                                                                                                                                                                                                                                                 |
| `GOMNOM_AI_MAX_RETRIES`              | `2`                                               | Retries on timeouts, 429 and 5xx (with backoff).                                                                                                                                                                                                                                                              |
| `GOMNOM_AI_MAX_OUTPUT_TOKENS`        | `16000`                                           | Output limit per request.                                                                                                                                                                                                                                                                                     |
| `GOMNOM_AI_PRICE_INPUT_CENTS`        | `0`                                               | Price in cents per million input tokens, for budgets and metrics (0 for local models).                                                                                                                                                                                                                        |
| `GOMNOM_AI_PRICE_OUTPUT_CENTS`       | `0`                                               | Price in cents per million output tokens.                                                                                                                                                                                                                                                                     |
| `GOMNOM_AI_MAX_REQUESTS_PER_MONTH`   | `300`                                             | Provider requests per household and calendar month in `internal_provider` mode, independent of prices; `0` = no cap. Stops costs even when the prices are not set.                                                                                                                                            |
| `GOMNOM_SMTP_HOST`                   | –                                                 | SMTP server for e-mail; empty disables e-mail (invitations then only as links).                                                                                                                                                                                                                               |
| `GOMNOM_SMTP_PORT`                   | `587`                                             | SMTP port.                                                                                                                                                                                                                                                                                                    |
| `GOMNOM_SMTP_TLS`                    | `starttls`                                        | `starttls` (required, port 587), `tls` (port 465) or `none` (only for local test servers such as Mailpit).                                                                                                                                                                                                    |
| `GOMNOM_SMTP_USERNAME`               | –                                                 | SMTP user; empty for no authentication.                                                                                                                                                                                                                                                                       |
| `GOMNOM_SMTP_PASSWORD`               | –                                                 | SMTP password; prefer `GOMNOM_SMTP_PASSWORD_FILE`.                                                                                                                                                                                                                                                            |
| `GOMNOM_SMTP_FROM`                   | –                                                 | Sender, e.g. `GoMnom <gomnom@example.org>`; required with a host.                                                                                                                                                                                                                                             |
| `GOMNOM_FRONTEND_URL`                | –                                                 | External PWA for links in notifications when this instance runs headless. Without it (and without UI plus public URL), messages carry no links.                                                                                                                                                               |
| `GOMNOM_VAPID_PRIVATE_KEY`           | generated                                         | Web Push key (base64url); prefer `_FILE`. Without it, a key is generated on first start and kept in the database. Changing it invalidates all push subscriptions.                                                                                                                                             |
| `GOMNOM_VAPID_SUBJECT`               | public URL or `mailto:` of the sender             | Contact for push services (`mailto:` or `https://`).                                                                                                                                                                                                                                                          |
| `GOMNOM_SIGNUP_ENABLED`              | `false`                                           | Allow anyone to create an account with a household of their own (hosting). Off: accounts only through invitations and the CLI.                                                                                                                                                                                |
| `GOMNOM_MCP_HTTP_ENABLED`            | `true`                                            | Remote MCP endpoint `/mcp` with OAuth for AI apps (ChatGPT, Claude, Claude Code; [ADR 0013](adr/0013-remote-mcp-endpoint.md)). Only active with an https `GOMNOM_PUBLIC_BASE_URL` (or a loopback one) and the PWA.                                                                                            |
| `GOMNOM_QUOTA_HOUSEHOLDS_PER_USER`   | `10`                                              | Households one account may belong to; `0` = no limit.                                                                                                                                                                                                                                                         |
| `GOMNOM_QUOTA_MEMBERS_PER_HOUSEHOLD` | `20`                                              | Members per household; `0` = no limit.                                                                                                                                                                                                                                                                        |
| `GOMNOM_QUOTA_RECIPES_PER_HOUSEHOLD` | `5000`                                            | Recipes per household; `0` = the built-in maximum (5000).                                                                                                                                                                                                                                                     |
| `GOMNOM_REQUIRE_2FA`                 | `off`                                             | Require a second factor ([ADR 0016](adr/0016-two-factor-authentication.md)): `off`, `managers` (owners and admins of at least one household) or `all`. Accounts with a password then need an authenticator app; accounts without a password (passkey or OIDC only) already meet it. Checked on every request. |
| `GOMNOM_TOTP_KEY`                    | generated                                         | Key for the authenticator app secrets: 32 bytes as base64 or 64 hex characters (`openssl rand -base64 32`); prefer `_FILE`, kept apart from backups. Without it, a key is generated on first start and kept in the database. Changing it invalidates all authenticator app setups.                            |
| `GOMNOM_ENV_FILE`                    | `.env`                                            | Dotenv file; a missing default file is ignored, a missing explicit one is an error.                                                                                                                                                                                                                           |

## Running with Docker Compose

```bash
cp .env.example .env
docker compose up -d                    # http://127.0.0.1:8080
docker compose --profile proxy up -d    # plus Caddy with HTTPS for GOMNOM_DOMAIN
docker compose --profile dev up -d      # plus Mailpit for e-mail tests (http://127.0.0.1:8025)
docker compose logs -f gomnom
```

- Data is stored in `./volumes/gomnom` (bind mount). The container runs as `GOMNOM_UID:GOMNOM_GID` (default 1000:1000) with a read-only root filesystem and no capabilities.
- The `proxy` profile starts Caddy, which obtains a Let's Encrypt certificate for `GOMNOM_DOMAIN`; ports 80 and 443 must be reachable. `GOMNOM_TRUSTED_PROXIES` defaults to the Docker network range so the client address and HTTPS are detected correctly. Narrow it to Caddy's address if other containers share that network: every trusted peer can set the client address seen by rate limits.
- `GOMNOM_IMAGE` selects the image (default `ghcr.io/realnerdoe/gomnom:edge` until 1.0). `docker compose up -d --build` builds from source.
- Images: `ghcr.io/realnerdoe/gomnom` (`edge` and `sha-…` from `canon`, versions from release tags) and `nerdoe/gomnom` on Docker Hub (release tags and `edge`). Both are multi-arch (amd64, arm64) with SBOM and provenance. Docker Hub (images and the description from `.github/dockerhub/`) is only served while the repository variable `DOCKERHUB_ENABLED` is `true`; it needs the secrets `DOCKERHUB_USERNAME` and `DOCKERHUB_TOKEN`.

## CLI

```text
gomnom run                     start the server (default)
gomnom migrate                 apply pending migrations and exit
gomnom backup <file>           consistent backup, safe while running
gomnom restore [--force] <file>
                               replace the database (server must be stopped)
gomnom user create-owner --email <e-mail> --name <name> [--household <name>]
                  [--timezone <tz>] [--locale de|en] --password-stdin
                               create a user owning a new household
gomnom user set-password --email <e-mail> --password-stdin
                               reset a password, sign out everywhere
gomnom user reset-2fa --email <e-mail>
                               remove a lost authenticator app (the person is e-mailed)
gomnom user list               list accounts
gomnom user disable|enable --email <e-mail>
                               block an account (signs it out) or unblock it
gomnom household list          list households with members and recipes
gomnom household delete --id <id> --name <exact name>
                               delete a household with all its data
gomnom mcp --url <instance>    MCP server for agents (token in GOMNOM_MCP_TOKEN)
gomnom seed --household <id>   add the vegetarian starter recipes
gomnom nutrition import …       import nutrition data per 100 g (CSV, --basis official|manufacturer|estimated)
gomnom healthcheck             probe /healthz (used by the container HEALTHCHECK)
gomnom version
```

In Compose: `docker compose exec gomnom /gomnom <command>`.


## Navigation

- **Main tabs**: Overview, Vote, Meal plan, Shopping, Ratings. Each member chooses which of them to show and in what order (*Account → Navigation*); the first tab is their start page, and hidden pages stay reachable through links. The order is stored with the account and applies on every device.
- **Manage household** (the gear next to the household switcher): *Kitchen* with Recipes, Ingredients and Pantry, *Household* with General, Members, Nutrition target, Recommendations, Notifications, AI, and for owners and admins Integrations and Activity. Everything there belongs to the selected household.
- **User menu** (the avatar, top right): *Account* (sign-in, notifications, calendar feed, data, navigation), *Allergies and intolerances* (per household, only the member sees and changes them), language, sign-out.
- What each role (owner, admin, member) may do: [roles.md](roles.md).
- Page names in this document (*Members*, *AI*, *Integrations*, …) refer to that menu.

## Recipes and ingredients

- The built-in ingredient catalog (`seed/catalog.json`, CC0) is loaded at startup. Households add their own ingredients; built-ins are read-only.
- Recipes are versioned: every change stores a new version, older versions stay readable (`/recipes/{id}/versions/{n}`).
- Lines that do not match the catalog are kept as *unmapped* and listed for review; while a recipe has unmapped lines its diet suitability is `unknown`. Recipes the weekly vote leaves out fall into two kinds. *Excluded* recipes break a rule on purpose (household diet, a member's allergens or excluded ingredients, a missing appliance): the recipe list hides them behind a summary with a "Show" toggle. *Incomplete* recipes only lack information (unmapped lines, so diets and allergens cannot be checked): they stay in the list with a red edge, and the overview lists them under "Action needed" with a link to each. A member's rule is never attributed to the member.
- **Recipes to look up**: any member can switch off "Propose in votes" in the recipe editor, e.g. for cakes, sauces or holiday dishes (`PUT`/`DELETE /recipes/{id}/vote-exclusion`, no new version). Proposals from the archive, AI suggestions and recurrence rules then leave the recipe out, and a recurrence rule rests; it is not listed as a vote blocker. Owners and admins can still add it to a vote by hand. The list marks such recipes "Not in votes" and filters by them (`inVotes`); export and import keep the mark.
- About 30 vegetarian starter recipes (CC0) can be added from the PWA (owners and admins) or with `gomnom seed --household <id>`.
- Recipes can be imported from web pages with schema.org data (`POST /recipes/import-url`). The server fetches only public http(s) addresses on ports 80/443, checks every redirect and the resolved address of every connection, and limits pages to 2 MiB and 10 seconds. Imported recipes stay private to the household; the page is kept as source.
- Prices are kept per household in its currency (owners and admins pick it under *General → Prices*, any ISO 4217 code; amounts are stored in the smallest unit, e.g. cents, and never converted). There are two kinds ([ADR 0018](adr/0018-catalog-data.md)):
  - **Observations**: what the household paid, with date, store and source (history included). Up to 90 days they are *current*, up to 365 days *outdated* (still used, but marked); both limits can be changed per household.
  - **Reference price**: one researched or estimated price per ingredient with source and region. It applies when no observation is usable and never enters the history.
- Nutrition data per 100 g (including saturated fat) always carries a basis: *official* (a food composition database), *manufacturer* (package label) or *estimated*; official and manufacturer values need a checkable reference. GoMnom ships values for all 151 built-in ingredients ([`seed/nutrition.csv`](../../seed/nutrition.csv)) from USDA FoodData Central (public domain) and the German Bundeslebensmittelschlüssel 4.0 of the Max Rubner-Institut (CC BY 4.0); every value names its source and reference, terms in [`seed/LICENSE`](../../seed/LICENSE). The operator can replace them per ingredient (`gomnom nutrition import --source "Own lab" --as-of 2026-04 --basis official file.csv`); an import is never overwritten by a later update of the bundled data. The household's own values win over both.
- `GET /recipes/{id}/estimate` returns cost and nutrition per serving with the currency, the coverage ("prices for 9 of 10 ingredients", per nutrient) and the cost split into current, outdated and reference prices. A value that cannot be computed is `null` (unknown), never 0, and the lines responsible are listed. Estimates, not medical advice.
- Every member may edit prices, reference prices and nutrition data; every change is in the activity log with old and new values, person and app.
- `GET /recipes/export` and `POST /recipes/import` move recipes between households and instances (all or nothing, up to 200 per request).
- **Sharing a recipe** ([ADR 0015](adr/0015-recipe-sharing.md)): owners and admins create a link to the current version on the recipe page (single use, valid 1, 7, 14 or 30 days, revocable, optionally without the source). Anyone signed in to the instance who opens it sees that one recipe and saves an independent copy in one of their households or declines; either ends the link at once. The copy has origin `shared` and shows "Shared by <household>". The household's own ingredients are matched by name or become unmapped lines; nothing else of the sharing household is visible, and it only sees whether a link was accepted or declined, not by whom. The token is in the URL fragment (`/share#gms_…`), so it never reaches server logs.

## Weekly cycle and vote

- The household's diet is one level: none, pescatarian, vegetarian or vegan (every vegan dish is vegetarian, every vegetarian dish pescatarian). Gluten- and lactose-free are added on top; every dish must meet all of them. Profiles that had several levels keep the strictest one (migration 0027), which is the rule the vote applied anyway.
- For every household the server plans the next week in a cycle: proposals are drawn from the archive (hard rules first: the household's diet and intolerances, members' allergens, appliances; nothing chosen in the last three weeks; due recurring favorites first and marked), the vote opens and closes at the household's deadlines, then the winners are chosen.
- Votes: love (2), like (1), neutral (0), dislike (−1), veto (excludes; at most 3 per person and cycle). A missing vote counts 0 but is shown apart from neutral. During the vote everyone sees who is done, never how others voted.
- Ties are broken by the lowest single vote, then fewer dislikes, then more loves; a remaining tie at the boundary is drawn by lot, or decided by a runoff ("choose m of n") from three voters on. Every decision is stored with its stage and lottery result and never drawn again.
- The vote closes early when everyone is done. If the server was down for the whole voting window, no vote is opened afterwards; the proposals are drawn by lot and the cycle says so.
- Owners and admins can skip a week (also ahead), cancel a running vote, add or remove proposals, retry after the archive was too small and, for a cycle that needs attention, choose the winners themselves (with a reason, audited). When vetoes leave fewer candidates than slots, replacements from the archive are added right away; without replacements the cycle needs attention before the deadline.

## Meal plan

- When a vote is decided, the planner places the winners on the household's cooking slots: appliances must be available that day (household appliances and per-day limits such as "no oven on Mondays"), leftovers stay within their shelf life (household cap, default 2 days; rice 1 day), and quicker dishes go to days with an effort limit. A batch is cooked once for all the days it covers. If no placement satisfies the rules, the cycle needs attention instead of swapping a winner.
- Portions follow who eats at home: members mark days they are away; a published plan then gets a new version with adjusted portions. Owners and admins can move dishes between slots; every change is a new version, older versions stay readable.
- Owners and admins can call off a cooking, e.g. when the household eats out, also afterwards for a day that is over and nobody cooked. For a batch they choose: cook it the next day for the days that are left (unless that day is over), or call it off entirely (its leftover days too). The shopping list follows, everyone in the household is notified (event `plan.cooking_canceled`, push by default), and the call-off can be undone as long as the dish was not cooked. A dish that was called off counts as not eaten, so it can be proposed again right away.
- Each member can create a personal calendar feed (Account → calendar): a secret iCal URL for calendar apps with the dish names of the plans around today, nothing else. Anyone with the URL can read it; creating it again replaces the URL, revoking it stops it at once.

## Shopping list and pantry

- Every plan version computes the week's shopping list: exact amounts from the scaled recipes, normalized per ingredient (g, ml, pieces), minus the pantry, rounded up to packages where the catalog knows them, in the order of a walk through the shop. Lines that cannot be added up (free text, units without a conversion) land in a review section, nothing is dropped. Known prices give a cost estimate; missing prices stay unknown.
- Checked and manual items survive plan changes. When a plan change needs more than was checked, the item shows a conflict until someone acknowledges it; items no longer needed are marked obsolete. Changing name or amount of a manual item is versioned: a stale edit is refused (412).
- The list works offline: the PWA keeps the last copy and queues changes, which are sent in order on reconnect; the server decides conflicts and shows them, never overwriting silently. Other devices follow within seconds via server-sent events (`/households/{id}/events`), with polling as fallback. Everything stored on the device is removed on logout.
- When recipes name an item differently from its catalog ingredient (e.g. "Vollkornreis" mapped to "Reis"), the shopping list and the pantry check say so: "in the recipe: Vollkornreis". Plurals and the ingredient's synonyms do not count.
- Checking off a catalog item offers to note what it cost: the amount comes from the list (after rounding to packages), the store is the one where a price was saved within the last hour (where you stand now), else the item's store or the last one used, and the week's stores are one tap away; the date is today; only the price needs typing. It never blocks the list, can be skipped, and a switch below the list turns it off on that device. The price is recorded as a real purchase (observation); offline it waits in the queue and is sent with an `Idempotency-Key`, so a retry never records it twice.
- **Check the pantry** before shopping: once a plan is published, the overview points to it and the shopping list offers it at the top. Each ingredient of the week shows its need; *Enough* sets the stock to at least that need, *None* to zero, or enter the exact amount at home. Answers are stored in the pantry, so the list (and later weeks) shrink right away; online only.
- The pantry holds stock per ingredient and unit with an optional minimum; below the minimum an item appears under *restock*. *Cooked* in cooking mode deducts the dish's ingredients once per cooking (never below zero, logged). *Copy as text* exports the list for a messenger.
- Service accounts with `shopping:read` can read the list, e.g. for a kitchen display.
- **Where to buy** ([ADR 0019](adr/0019-store-per-item.md)): every item can carry a store and a product note for that week, usually set by an AI app after researching prices (`assign_stores`, scope `shopping:write`). The list and the copied text are then grouped by store; checked items keep theirs. Nothing is kept beyond the week.

## Ratings and recommendations

- After someone marks a dish as cooked (cooking mode), every member who ate that day can rate it within 14 days: taste 1–5, effort (easy, normal, too much), cook again (yes, maybe, no) and a private comment; everything is optional and can be skipped. One rating per person and cooking: leftover days add no second rating. At 20:00 on the cooking day the members who ate get a rating request (quiet hours apply).
- Members see their own ratings; the household sees only aggregates per recipe (average, count, effort and repeat wishes) without names. Comments stay private and never go to an AI.
- *Preferences* show explicit likes and dislikes (tags, ingredients) next to what the ratings suggest (smoothed towards neutral; an aversion needs at least three low ratings, a single bad evening is none). Explicit preferences only nudge suggestions; allergies, diets and other hard rules never change through feedback.
- The archive selection (Ranking V2) first leaves out what was eaten in the last three weeks and what someone did not want again within the last eight weeks. It scores the rest by smoothed satisfaction (neutral prior 3 of 5, weight 2), the least satisfied member (fairness), repeat wishes and time since the last use, and draws with a penalty for shared tags, appliances and main ingredient. Recipes some member rates below the fairness floor are left out while enough others remain.
- From a configurable number of rated recipes (default 8) the vote follows the mix of proven recipes, variations of them and new ones (default 40/40/20, split per class by largest remainder, so ±1 per class; a share without candidates is filled from the others). Below the threshold a diverse cold start is drawn. Owners and admins change weights, mix, threshold and the fairness floor under *Household → Recommendations*; every save is a new version. Each archive proposal shows why it was suggested.
- AI generation receives the household's feedback in aggregated form: well and poorly rated dishes, "not again" titles and liked or avoided styles, without names or comments.

## Nutrition target

Owners and admins can set a target split for the planned meals under *Household → Nutrition target*. It is off by default.

- **Split**: protein, fat and carbohydrates as shares of the energy (4, 9 and 4 kcal per gram), adding up to 100 %. Presets: *Balanced* 20/30/50 (after DGE/EFSA, default), *High protein* 30/30/40, *Low carb* 25/45/30, or a custom split.
- **Per portion**: fiber at least 10 g, salt at most 2 g, sugar at most 15 g (0 = off each). 10 g and 2 g are about a third of the daily 30 g and 6 g. Fiber counts as an absolute amount, not per 1000 kcal, because the daily need does not shrink with fewer calories.
- **Food groups** instead of vitamin numbers (which vary a lot with variety, storage and cooking): on how many days a week dinner brings vegetables (from 80 g per portion), legumes (from 40 g), fish (from 50 g) or meat and sausage including poultry (from 30 g). Default: vegetables every day, legumes and fish at least once, meat and sausage at most twice. Vegetarian and vegan households see no fish or meat goals, pescatarian ones no meat goal. The built-in ingredients are assigned (potatoes are no vegetables, as with the DGE); a household's own ingredients have no group yet.
- **Tolerance** in percentage points, not relative: by default ±5 per week and ±10 per day (each 0–25; the day at least as loose as the week). A day is usually a single dish; the week is what counts.
- **Effect**: the target is a hint, never a hard rule. The archive selection gets a score term "fits your nutrition target" (weight under *Recommendations*, default 0.15; unknown nutrition counts as neutral). AI generation receives the split as a soft goal. The meal plan shows actual against target for the week and per day, and the food groups. The planner never swaps a dish because of it.
- **Computation**: the week sums the grams of all eaten portions, leftovers included. Meals without complete nutrition data do not count; the coverage ("known for 5 of 7 meals") is shown. It is evaluated on read, so new nutrition data applies at once. Everything is an estimate, not medical dietary advice. GoMnom does not plan breakfast or snacks.

## Notifications

Members are notified by **Web Push** (per device, from the PWA) and **e-mail** (SMTP); nothing else (E13). Messages name the household, the week and the deadline, never votes, preferences or tokens.

- **Events**: vote open, reminder (12 hours before the vote closes, only to members who are not done), runoff open, plan published, plan needs a decision, AI suggestions missing; rating requests follow with ratings. Owners and admins choose per event whether it goes by push and/or e-mail and to everyone or only to owners and admins (*Manage household → Notifications*).
- **Members** (*Account*): turn on push per device, see and remove devices, confirm their e-mail address (a link that only confirms the address and does not sign in, valid 24 hours), switch e-mail off, set quiet hours, send a test message and see recent deliveries. Unconfirmed addresses get no notifications.
- **Quiet hours** (local time of the household) postpone a delivery until they end; nothing is dropped.
- **Delivery** runs outside the planning cycle: a failing mail server or push service never holds up a vote or a plan. Each event becomes one delivery per member and device; repeating the fan-out creates no duplicates. Failed deliveries are retried with backoff (up to five attempts). A push subscription the push service reports as gone (404/410) is removed; the other devices are not affected. If the server stops between sending and recording, one message may arrive twice.
- **Links** point to the PWA: to `GOMNOM_PUBLIC_BASE_URL` when the UI is on, otherwise to `GOMNOM_FRONTEND_URL`. Without either, messages carry no links (push may still open the app when the UI is served here).
- **Invitations** can also be sent by e-mail; the link then travels only in the mail. Confirmation and invitation mails need `GOMNOM_PUBLIC_BASE_URL`: their links are never built from the request's `Host` header, which a client controls. At most 30 open invitations per household and 10 invitation mails per hour per member and per household.
- Push endpoints come from browsers; GoMnom only sends to public `https` addresses. iOS and iPadOS deliver Web Push only to PWAs added to the home screen.
- For development, `docker compose --profile dev up -d` starts Mailpit (UI on `http://127.0.0.1:8025`); point `GOMNOM_SMTP_*` at `mailpit:1025` with `GOMNOM_SMTP_TLS=none`.

## AI

AI is optional and **off for every household until an owner or admin opts in** on the *AI* page (E21). It only ever proposes; GoMnom validates every result and keeps votes, permissions, food rules and shopping amounts to itself. AI output is treated as untrusted data.

- **Modes** (`GOMNOM_AI_MODE`): `external_agent` (default) creates jobs that a local agent takes through the API; `internal_provider` additionally runs a worker in the server that calls a direct provider (`GOMNOM_AI_*`); `disabled` creates no jobs.
- **Jobs**: `recipe.generate` adds new or reused recipes to the weekly vote (*recipes per vote* in the settings; the archive fills the rest); `mealplan.suggest_order` suggests a better order for a published plan, which owners and admins apply by click as a new plan version; `ingredient.suggest_mapping` suggests catalog ingredients for free-text recipe lines, which members apply as a new recipe version.
- **Validation**: new recipes need catalog ingredient ids; diets, members' allergens and appliances are checked by the core, not by the model. Rejected results come back with concrete errors and may be corrected three times per attempt; a job has three attempts.
- **Reliability**: leases, deadlines and attempts live in the database, so restarts do not reset running leases. A late result (deadline passed, vote or plan moved on) is discarded and audited. If the agent is offline or a provider fails, times out or the budget is used up, the vote opens from the archive as usual (or the cycle needs attention when the archive is too small).
- **Data shared**: the week, the household's diets, appliances, servings and time targets, the union of members' allergens (no names), titles of liked, recent and proposed recipes, archive candidates and the ingredient catalog. Never names, e-mail addresses, votes or IDs of people.
- **Budget**: direct providers are limited per household and calendar month (UTC) in cents, computed from the configured prices, and by a number of requests (`GOMNOM_AI_MAX_REQUESTS_PER_MONTH`, default 300). With prices of 0 the cent budget cannot run out; GoMnom warns at startup when that happens for a remote provider, and only the request cap limits costs; every call is recorded with tokens, cost, model and prompt version. Results show who produced them (agent name, or provider, model and prompt version). Metrics: `gomnom_ai_jobs_total`, `gomnom_ai_provider_requests_total`, `gomnom_ai_tokens_total`, `gomnom_ai_cost_cents_total`, `gomnom_ai_provider_request_seconds`.
- **AI apps**: ChatGPT, Claude and Claude Code connect by address at `/mcp`, act on behalf of the person who consents and can also search and add recipes; setup in [ai-apps.md](ai-apps.md), design in [ADR 0013](adr/0013-remote-mcp-endpoint.md).
- **Local agent**: create a service account with `jobs:claim` and `jobs:complete` and follow [`skills/meal-planning/SKILL.md`](../../skills/meal-planning/SKILL.md) (curl examples, schemas, rules). The same API is available to MCP clients via `gomnom mcp --url <instance>` (token in `GOMNOM_MCP_TOKEN`); step by step for Claude Code: [ai-apps.md](ai-apps.md).

## Sign-in

- **Passkeys** (fingerprint, face or device PIN) are the preferred sign-in; passwords remain as a fallback. Each member manages passkeys and recovery codes under *Account*.
- Passkeys need a secure context and a host name: HTTPS with a domain, or `localhost` for testing. They do not work on plain HTTP in the LAN or via an IP address such as `http://192.168.1.10:8080`.
- The WebAuthn relying party is the host of `GOMNOM_PUBLIC_BASE_URL`; without it, the host of the request is used. Changing the domain later invalidates existing passkeys.
- **Recovery codes**: ten one-time codes per member, shown once. They sign in when passkeys and password are lost, without password or second factor: each code is a complete credential, so keep printed codes like a key. Afterwards the member should add a new passkey.
- **Authenticator app** (TOTP, [ADR 0016](adr/0016-two-factor-authentication.md)): under *Account → Sign-in and security* a member can add an app such as Aegis, 2FAS or a password manager (QR code made on the server, 6 digits, 30 seconds). Signing in with a **password** then takes a second step: a code from the app, a passkey of the account or a recovery code. Passkey, OIDC and recovery code sign-ins never ask for it. A pending sign-in lasts five minutes and five attempts, a code is never accepted twice, and failed codes count against the same rate limit as wrong passwords. Setting up the app also creates recovery codes if there are none; setting it up or removing it sends an e-mail to the person (with SMTP).
- `GOMNOM_REQUIRE_2FA=managers|all` makes the second factor mandatory. Who has a password but no authenticator app only reaches *Account* until it is set up; the API answers `403 second-factor-setup-required` to everything else.
- Adding or removing passkeys or the authenticator app and creating recovery codes require a sign-in within the last ten minutes; the PWA asks for the password (plus a code with an authenticator app) or a passkey.
- **OpenID Connect** (optional): with `GOMNOM_OIDC_*` set, the sign-in page offers "Sign in with <name>". Register GoMnom at the provider as a confidential (or public PKCE) client with the redirect URI `<public URL>/api/v1/auth/oidc/callback`. Members first sign in another way and link their identity under *Account*; GoMnom never matches accounts by e-mail address. Authorization code flow with PKCE, state bound to the browser, nonce and ID-token signature checked.
- **New members** join through invitation links (*Members → Invite someone*): one-time, valid for 1, 7 or 30 days, revocable. The token sits in the URL fragment (`/invite#…`), so it never reaches server or proxy logs. Invitees without an account create one on the invitation page; there is no open sign-up.
- Every change to the sign-in (password, passkeys, recovery codes, authenticator app) and every sign-in with a recovery code is mailed to the person, if SMTP is set up. A password change, a reset by the operator and disabling an account also disconnect the person's AI apps ([ADR 0013](adr/0013-remote-mcp-endpoint.md)).
- Locked out completely: an operator can reset the password with `gomnom user set-password --email <e-mail>` and remove a lost authenticator app with `gomnom user reset-2fa --email <e-mail>`.

## Integrations and API tokens

Owners and admins create **service accounts** under *Integrations* for the local AI agent or other tools. Each has a name, a set of scopes and a token `gmn_…` that is shown once and expires after 30, 90 or 365 days. A token belongs to the household, not to the person who created it: it keeps working when that person leaves or loses the admin role. Revoke tokens that are no longer needed when people leave.

```bash
curl -H "Authorization: Bearer gmn_…" https://meals.example.org/api/v1/service-accounts/me
```

- A token acts only for its household and only within its scopes: `household:read`, `recipes:read`, `recipes:write`, `nutrition:write`, `prices:write`, `prices:estimate`, `jobs:claim`, `jobs:complete`, `calendar:read`, `shopping:read`, `shopping:write`. Writes with the three catalog scopes are limited to 500 per token and day.
- Tokens can never act as a person: account, member, invitation and voting operations answer 403.
- Requests with `Authorization: Bearer` ignore cookies and need no CSRF token.
- *Edit* changes name and scopes in place; the token stays the same, and removed scopes stop working at once. *New token* replaces the token immediately; deleting the account revokes it. Creating, rotating and changing scopes need a recent sign-in.
- Only a SHA-256 hash and a short hint (`gmn_Ab3dE9…`) are stored. The `gmn_` prefix lets secret scanners detect leaked tokens.

## Backup and restore

- **Automatic:** before applying migrations to an existing database, GoMnom writes a backup to `GOMNOM_BACKUP_DIR`.
- **Manual:** `make backup` (Compose) or `gomnom backup <file>`. Backups use SQLite `VACUUM INTO`, are consistent while the server runs and are created with mode `0600`. They contain personal data, including dietary restrictions: store them encrypted.
- **Restore:** stop the server, then `gomnom restore --force <file>`. The backup is checked (`integrity_check`, schema version not newer than the binary); the replaced database is kept as `<db>.replaced-<time>`. Pending migrations run on the next start.

Do not copy the database file alone while the server runs: the WAL file belongs to it.
- **Upgrade test:** CI restores a backup written by the previous release into the new build and checks that it migrates and serves the same data, including old recipe versions (`scripts/upgrade-test.sh <image> [previous version]`).
- Exports and account deletion: see [privacy](privacy.md).

## API

- Base path `/api/v1`, JSON, errors as RFC 9457 Problem Details (`application/problem+json`).
- The OpenAPI document is served at `/api/v1/openapi.yaml`.
- `X-Request-ID` is accepted (if well-formed) or generated and appears in logs and error bodies.
- `Idempotency-Key` on writes makes retries safe for 24 hours; a different body with the same key returns 422.
- Versioned resources require `If-Match` on updates (412 on mismatch, 428 when missing).
- Lists use opaque cursors: `?cursor=…&limit=…` (max 200).
- `/healthz` (liveness) and `/readyz` (database reachable and migrated) live outside the versioned API.

## Development

Requirements: Docker with buildx. Go and Node run in the official images; caches go to `./.cache`.

```bash
make help            # list targets
make test            # Go tests with race detector
make lint vuln       # golangci-lint, govulncheck
make web-install     # npm ci (once)
make web-test web-lint web-typecheck api-lint
make generate web-gen  # regenerate code from api/openapi.yaml
make drift           # fail if generated code is outdated
make check           # all of the above
make build           # container image gomnom:dev
make e2e             # Playwright against the image, UI on and off
make nutrition-data  # rebuild seed/nutrition.csv from USDA and BLS (after editing seed/nutrition-mapping.csv or nutrition-extra.csv)
```

Frontend with hot reload: run the server (`make up` or `go run ./cmd/gomnom`), then `npm run dev` in `web/`; Vite proxies `/api` to `GOMNOM_DEV_API` (default `http://localhost:8080`).

Repository layout:

```text
cmd/gomnom/          binary and CLI
api/                 OpenAPI contract, codegen config
internal/config      configuration loading
internal/storage     SQLite, migrations, backup, idempotency store
internal/httpapi     HTTP server, generated API, middleware
internal/webui       embedded PWA
internal/metrics     Prometheus collectors
web/                 Vue 3 PWA, unit and e2e tests
deploy/              Caddyfile
docs/                documentation (en/de), ADRs
```

## Architecture decisions

| ADR                                                       | Topic                                                                  |
| --------------------------------------------------------- | ---------------------------------------------------------------------- |
| [0001](adr/0001-names-and-conventions.md)                 | Names and conventions                                                  |
| [0002](adr/0002-sqlite-storage.md)                        | SQLite storage with writer and reader pools                            |
| [0003](adr/0003-spec-first-openapi.md)                    | Spec-first OpenAPI with code generation                                |
| [0004](adr/0004-trunk-branch-canon.md)                    | Trunk branch `canon` and releases                                      |
| [0005](adr/0005-license-headers.md)                       | License, SPDX headers, content licenses                                |
| [0006](adr/0006-voting-rules.md)                          | Voting and selection rules                                             |
| [0007](adr/0007-delivery-phases.md)                       | Delivery in phases, image publishing                                   |
| [0008](adr/0008-notification-channels.md)                 | Notification channels: Web Push and e-mail                             |
| [0009](adr/0009-authentication.md)                        | Authentication                                                         |
| [0010](adr/0010-upgrade-test-published-releases.md)       | Upgrade test against published releases only                           |
| [0011](adr/0011-recipe-deletion-and-export-permission.md) | Deleting recipes and exporting the household                           |
| [0012](adr/0012-personal-ingredient-exclusions.md)        | Personal ingredient exclusions                                         |
| [0013](adr/0013-remote-mcp-endpoint.md)                   | Remote MCP endpoint                                                    |
| [0014](adr/0014-system-maintainer.md)                     | System maintainer on a separate port                                   |
| [0015](adr/0015-recipe-sharing.md)                        | Sharing recipes by invitation                                          |
| [0016](adr/0016-two-factor-authentication.md)             | Two-factor authentication                                              |
| [0017](adr/0017-recipe-platform.md)                       | Connection to a recipe platform                                        |
| [0018](adr/0018-catalog-data.md)                          | Nutrition provenance, reference prices, catalog maintenance by AI apps |
| [0019](adr/0019-store-per-item.md)                        | Where to buy: a store per shopping list item                           |
