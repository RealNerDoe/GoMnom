# Implementation status

What GoMnom covers, by development phase, with the tests that back each phase's acceptance criteria. Decisions are in the ADRs (`docs/en/adr`); changes after the first release candidate `1.0.0-rc1` are proposed as new ADRs.

| Phase | Scope                                                                            | Status |
| ----- | -------------------------------------------------------------------------------- | ------ |
| 0     | Foundation: repository, config, storage, HTTP, OpenAPI, PWA shell, CI, container | done   |
| 1     | Identity, roles, households, tokens, passkeys/password/OIDC                      | done   |
| 2     | Recipes, ingredient catalog, units, seed recipes, import                         | done   |
| 3     | Cycle state machine, scheduler, voting, selection, audit                         | done   |
| 4     | Constraint planner, batches, plan versions, iCal                                 | done   |
| 5     | Shopping list, pantry, packages, costs, offline list, SSE                        | done   |
| 6     | Agent job API, skill, direct AI providers                                        | done   |
| 7     | Outbox dispatcher, Web Push, e-mail                                              | done   |
| 8     | Ratings, statistics, ranking V2                                                  | done   |
| 9     | E2E, accessibility, privacy export, backup tests, 1.0                            | done   |

## Phase 0: foundation

| Task                                                                                                               | State |
| ------------------------------------------------------------------------------------------------------------------ | ----- |
| Repository basics (README, LICENSE, SECURITY, CONTRIBUTING, editorconfig, ignore files)                            | done  |
| ADRs 0001–0009 (en/de)                                                                                             | done  |
| Configuration: env + optional dotenv, `_FILE` secrets, validation, unknown-key warnings                            | done  |
| SQLite writer/reader pools, migration runner with checksums and FK-off path, backup/restore, process lock          | done  |
| HTTP server: request ID, trusted proxies, access log, recovery, security headers, CSP, timeouts, graceful shutdown | done  |
| Problem Details, idempotency keys, ETag/If-Match, cursor pagination (shared building blocks)                       | done  |
| `/healthz`, `/readyz` with schema version, `/api/v1/system/info`, `/api/v1/openapi.yaml`                           | done  |
| OpenAPI 3.1 contract, oapi-codegen server, openapi-typescript client, drift checks                                 | done  |
| Prometheus metrics on a separate listener                                                                          | done  |
| Vue 3 PWA shell: i18n (de/en), manifest, icons, app-shell service worker, offline notice                           | done  |
| UI switch: headless mode without any UI route                                                                      | done  |
| Dockerfile (multi-stage, distroless, multi-arch), Compose with Caddy profile, Makefile                             | done  |
| CI: Go, golangci-lint, govulncheck, web lint/typecheck/test/audit, OpenAPI lint, e2e, image publishing             | done  |
| Dependabot (gomod, npm, actions, docker)                                                                           | done  |

### Acceptance

| Criterion                                                                   | Evidence                                   |
| --------------------------------------------------------------------------- | ------------------------------------------ |
| Clean checkout builds locally (Docker only) and in CI                       | `make check`, CI                           |
| Container starts, `/healthz` 200, `/metrics` reports basics                 | e2e, `internal/metrics` tests              |
| UI off: no assets, manifest or service worker (404), API reachable          | `TestUIToggle`, `web/e2e/headless.spec.ts` |
| Hashed assets `immutable`, `index.html`/`sw.js` `no-cache`                  | `internal/webui` tests, e2e                |
| Same Idempotency-Key with other body → 422, repeat → stored response        | `TestIdempotency`                          |
| Images `ghcr.io/realnerdoe/gomnom` and `nerdoe/gomnom` with the same digest | publish job (first release)                |

## Phase 1: identity, roles, households

| Step | Scope                                                                                               | State |
| ---- | --------------------------------------------------------------------------------------------------- | ----- |
| 1/5  | Password sign-in, sessions, CSRF, rate limits, households, profile, members, roles, audit, CLI      | done  |
| 2/5  | Passkeys (discoverable, user verification), recovery codes, re-authentication for sensitive actions | done  |
| 3/5  | Invitations, multi-household management (create, leave, transfer, delete)                           | done  |
| 4/5  | Service accounts with scopes, bearer tokens                                                         | done  |
| 5/5  | OIDC (authorization code + PKCE, explicit linking)                                                  | done  |

## Phase 2: recipes and ingredients

| Step | Scope                                                                                                                                                                                                                                  | State |
| ---- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----- |
| 1/6  | Exact quantities and units (`internal/quantity`), built-in CC0 ingredient catalog (`seed/catalog.json`), own ingredients per household, matching of ingredient texts                                                                   | done  |
| 2/6  | Recipes with immutable versions, validation, unmapped ingredients, appliance settings with safety limits, search, favorites, recurring favorites                                                                                       | done  |
| 3/6  | 33 vegetarian CC0 starter recipes, `gomnom seed`, JSON import and export, request body limits                                                                                                                                          | done  |
| 4/6  | URL import (schema.org JSON-LD) behind an SSRF guard (`internal/netguard`), LAN allowlist, rate limit                                                                                                                                  | done  |
| 5/6  | Household prices with history, nutrition per 100 g (operator import, household values), recipe estimates where missing values stay unknown, never 0                                                                                    | done  |
| 6/6  | PWA: recipe archive with search and filters, detail with exact scaling, estimate, favorites, recurrence and versions, editor with catalog suggestions and appliance settings, URL import, ingredient catalog with prices and nutrition | done  |

## Phase 3: weekly cycle and vote

| Step | Scope                                                                                                                                        | State |
| ---- | -------------------------------------------------------------------------------------------------------------------------------------------- | ----- |
| 1/4  | `Select()` with tie-breaks, lottery and runoff (property and χ² tests); week and deadline calculation (DST, ISO week 53)                     | done  |
| 2/4  | Cycle storage, state machine with CAS transitions, scheduler (tick/next wake, fake clock), proposals from the archive, voting and runoff API | done  |
| 3/4  | Replacements for vetoed proposals before the deadline, skip (also ahead), cancel, retry, add and remove proposals, admin override (audited)  | done  |
| 4/4  | PWA: vote with server confirmation, "done" signal, participation, runoff view, results, admin actions                                        | done  |

## Phase 4: plan and calendar

| Step | Scope                                                                                                                                          | State |
| ---- | ---------------------------------------------------------------------------------------------------------------------------------------------- | ----- |
| 1/4  | Planner: winners on slots with appliances per day, shelf life (rice one day), effort wishes, absences; never swaps a winner; food safety hints | done  |
| 2/4  | Plan versions at publish (unsolvable → needs attention), absences, plan changes by owners and admins (v+1)                                     | done  |
| 3/4  | iCal feed per user (secret, revocable, dish names only, RFC 5545)                                                                              | done  |
| 4/4  | PWA: week plan, cooking and leftover days, cooking mode, absences, calendar settings, day rules                                                | done  |

## Phase 5: shopping, pantry and costs

| Step | Scope                                                                                                                                                                                                                                    | State |
| ---- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----- |
| 1/2  | Shopping list from every plan version (exact sums, pantry, packages, prices, review section), checked and manual items across recomputation with conflicts, offline operations, pantry with minimums, cooked deduction, text export, SSE | done  |
| 2/2  | PWA: shopping list with offline queue and live updates, pantry, cooked in cooking mode                                                                                                                                                   | done  |

## Phase 6: AI

| Step | Scope                                                                                                                                                                                                                                                                               | State |
| ---- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----- |
| 1/2  | Agent job API (claim, heartbeat, complete, fail; leases, deadlines, attempts, corrections), `recipe.generate`, `mealplan.suggest_order`, `ingredient.suggest_mapping`, skill, MCP adapter, internal worker with OpenAI-compatible and Anthropic providers, budgets, metrics, opt-in | done  |
| 2/2  | PWA: AI settings with data disclosure and budget, agent and job status, suggestions to apply in plan and recipe                                                                                                                                                                     | done  |

### Acceptance

| Criterion                                                                           | Evidence                                                                                    |
| ----------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------- |
| A local agent produces validated proposals without database access                  | `TestAgentGeneratesValidatedProposals`, `TestAgentJobsThroughTheAPI`                        |
| A repeated complete is harmless; a late one is discarded and logged                 | `TestAgentGeneratesValidatedProposals`, `TestLateAndOfflineAgent`                           |
| A restart does not reset agent leases                                               | `TestLeaseSurvivesRestart`                                                                  |
| Agent offline: the archive fills the vote                                           | `TestLateAndOfflineAgent`                                                                   |
| Provider failure, timeout or exhausted budget fall back, never fail the cycle       | `TestInternalProviderFailuresFallBack`, `TestBudgetStopsProviderCalls`, `internal/ai` tests |
| Prompt injection ("ignore allergies") is caught by the core against a provider stub | `TestInternalProviderCatchesInjection`                                                      |

## Phase 7: notifications

| Step | Scope                                                                                                                                                                                                                                                                                                 | State |
| ---- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----- |
| 1/2  | Outbox fan-out with dedupe keys, delivery with backoff, Web Push (VAPID, generated keys, SSRF guard, 404/410 cleanup), SMTP (STARTTLS/TLS, text and HTML), e-mail verification, invitations by e-mail, quiet hours, voting reminder, settings per household and event, test messages, Mailpit profile | done  |
| 2/2  | PWA: push per device (service worker), e-mail and quiet hours, test message, delivery status, household event settings, verify page, invitation by e-mail; manual live test of Web Push via FCM in Chrome                                                                                             | done  |

### Acceptance

| Criterion                                                                       | Evidence                                                                 |
| ------------------------------------------------------------------------------- | ------------------------------------------------------------------------ |
| A failing channel does not block finalization; retries create no duplicates     | `TestDeliveryFailuresAndExpiredDevices`, `TestNotificationsAfterTheVote` |
| Headless mode creates no dead links                                             | `TestQuietHoursPostpone` (no link without UI and URLs), `linkBase`       |
| Messages contain no preferences or tokens                                       | `TestNotificationsAfterTheVote`, `internal/notify` tests                 |
| A message during quiet hours is delivered afterwards                            | `TestQuietHoursPostpone`                                                 |
| An expired push subscription is removed after 404/410 without disturbing others | `TestDeliveryFailuresAndExpiredDevices`, `TestPushSender`                |
| No live messages in CI, only stubs                                              | stub senders, fake SMTP server, httptest push service                    |

## Phase 8: ratings and recommendations

| Step | Scope                                                                                                                                                                                                                                                                                                                                                       | State |
| ---- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----- |
| 1/2  | Ratings per person and cooking after "cooked" (absent members excluded), rating requests at 20:00, aggregates without names, explicit and derived preferences, Ranking V2 (smoothed satisfaction, fairness floor, repeat wishes, recency, diversity, 40/40/20 mix above a threshold, cold start), versioned settings, explanations, feedback for generation | done  |
| 2/2  | PWA: rating, history, preferences, recommendation settings, "suggested because …"; e2e reuses one sign-in per worker (login rate limit)                                                                                                                                                                                                                     | done  |

### Acceptance

| Criterion                                                                                      | Evidence                                                                      |
| ---------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| A leftover day creates no second rating                                                        | `TestRatingsAfterCooking` (one rating per cooking, batch covers several days) |
| A following cycle contains the feedback context                                                | `TestRepeatNoExcludesAndFeedback`                                             |
| A "no" repeat wish excludes the recipe from the next archive selection                         | `TestRepeatNoExcludesAndFeedback`                                             |
| A single low rating creates no ingredient aversion                                             | `TestPreferencesAndAversion`, `TestSmoothingAndExplanation`                   |
| Cold start below the threshold; above it the mix keeps its shares (±1 per class from rounding) | `TestMixKeepsShares`, `TestBucketQuota`                                       |
| Deterministic for the same seed and fair to every member (property tests)                      | `TestRankIsDeterministicPerSeed`, `TestRankIsFairToEveryMember`               |

## Phase 9: hardening, operations, 1.0

| Step | Scope                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                        | State |
| ---- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----- |
| 1/4  | Self-registration (off by default), quotas, operator CLI (users, households), export per account and household, account deletion, privacy docs, backup and restore across an upgrade in CI, old recipe versions reproducible                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 | done  |
| 2/4  | Full simulated weekly cycle (2 and 5 members) with tie, lottery or runoff, e-mail through Mailpit, offline shopping list and ratings; axe on all core screens; keyboard and focus; no API data in caches or storage after logout; screen-reader checklist                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                    | done  |
| 3/4  | Operator documentation (Compose, proxies, Raspberry Pi arm64, metrics, backups, upgrade, hosting), k6 load test under CPU limits                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                             | done  |
| 4/4  | Independent security audit (no critical or high findings) and fixes: OIDC return path limited to local paths, mail links only from the public URL with limits on invitations, live streams end when access ends, offline shopping data bound to the account, password changes rate limited and setting a first password needs a recent sign-in, calendar tokens kept out of logs; after user testing: five main tabs each member arranges, household management behind a gear, weekly pantry check before shopping, optional nutrition target (energy split with tolerances, fiber, salt and sugar per portion, food groups per week; soft only, off by default), allergies and new service accounts on their own pages, nutrition target, recommendations and notifications as household pages, local e2e with Mailpit like CI; release candidate 1.0.0-rc1 | done  |

## After 1.0.0-rc1

Changes proposed as ADRs after the first release candidate.

| ADR  | Scope                                                                                                                                                                                                                                                                                                                                  | State           |
| ---- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------- |
| 0013 | Remote MCP endpoint with OAuth 2.1 for AI apps (recipes and AI jobs, acting as the person)                                                                                                                                                                                                                                             | done (rc4, rc5) |
| 0016 | Two-factor authentication: TOTP with QR code, two-step password sign-in (TOTP, passkey or recovery code), `GOMNOM_REQUIRE_2FA`, `gomnom user reset-2fa`; HTTP, service and E2E tests                                                                                                                                                   | done (rc6)      |
| 0015 | Sharing recipes by single-use link: preview, independent copy with origin `shared`, decline, status without names, ingredient matching by name; HTTP and E2E tests                                                                                                                                                                     | done (rc6)      |
| –    | Security audit of 1.0.0-rc6: sign-in limits counted before the check, AI app connections end with the account, names without control characters, security mails, AI request cap, rating summary from three raters, netguard ranges, idempotency only when signed in                                                                    | done (rc7)      |
| 0018 | Nutrition provenance (basis, source, author, saturated fat), reference prices, price age current/outdated, currency per household, catalog tools for AI apps (`nutrition:write`, `prices:write`, `prices:estimate`), bundled nutrition values for all 151 built-ins (USDA FoodData Central, BLS 4.0); HTTP, MCP, service and E2E tests | done (rc8)      |
| 0019 | Where to buy: store and product note per shopping list item, set by AI apps with `assign_stores` (`shopping:write`), list and copied text grouped by store; MCP tools `get_mealplan` and `get_shopping_list` for apps; HTTP and MCP tests with an app set up before the new scopes                                                     | done (rc11)     |
| 0014 | System maintainer on a separate port                                                                                                                                                                                                                                                                                                   | planned for 1.1 |
| 0017 | Connection to a recipe platform (accepted; HTTPS long polling, browser OAuth, behind `GOMNOM_RECIPE_PLATFORM_URL`)                                                                                                                                                                                                                     | planned for 1.1 |

## Open points

- Local image builds need Docker buildx (`docker buildx version`).
- Food groups cover the built-in ingredients only; a household's own ingredients have no group yet (needs a field in storage, API and the ingredient form).
