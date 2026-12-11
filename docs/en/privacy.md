# Privacy

GoMnom is self-hosted: all data stays in the operator's SQLite database. There is no telemetry, no tracking and no third-party resource in the app. This page lists what is stored, who sees it, what leaves the instance and how members get their data out or delete it. It describes the software; the operator is responsible for running it lawfully (e.g. under the GDPR).

## What is stored

| Data                                                                                                                                                         | Purpose                                      | Who sees it                                                                                                                                       |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------- |
| Account: e-mail, name, language, password hash (Argon2id), passkeys (public keys), authenticator app (encrypted secret), recovery codes (hashes), OIDC links | Sign-in                                      | the member; e-mail also owners and admins of their households                                                                                     |
| Sessions: browser, times                                                                                                                                     | Staying signed in                            | the member (*Account*)                                                                                                                            |
| Memberships and roles                                                                                                                                        | Households                                   | the household                                                                                                                                     |
| Allergens and excluded ingredients per account (for all households)                                                                                          | Hard rule when choosing dishes (health data) | only the member; others see that a recipe is excluded, never whose rule                                                                           |
| Votes and runoff picks                                                                                                                                       | The weekly vote                              | the member; during the vote others only see who is done, afterwards only results per dish                                                         |
| Absences                                                                                                                                                     | Portions                                     | the household                                                                                                                                     |
| Ratings (taste, effort, repeat wish) and private comments                                                                                                    | Recommendations                              | the member; the household sees aggregates without names, only from three people who rated; comments stay private                                  |
| Explicit preferences                                                                                                                                         | Recommendations                              | the member                                                                                                                                        |
| Recipes, plans, shopping lists, pantry, prices                                                                                                               | Planning                                     | the household                                                                                                                                     |
| Recipe links (ADR 0015): recipe version, validity, status (accepted or declined, never by whom); token only as hash                                          | Sharing a recipe                             | owners and admins; anyone with the link and an account on the instance sees that one recipe version and the household name until the link is used |
| Notification settings, push devices (endpoint and keys of the browser), delivery log                                                                         | Notifications                                | the member                                                                                                                                        |
| AI jobs and usage                                                                                                                                            | Suggestions                                  | the household                                                                                                                                     |
| Connected apps: app name, household, permissions, times; tokens only as hashes                                                                               | AI apps (ADR 0013)                           | the member; owners and admins see the household's connections                                                                                     |
| Activity log (who changed what)                                                                                                                              | Accountability                               | owners and admins; account-level entries stay with the operator                                                                                   |

Server logs contain IP addresses, paths and request IDs, but never tokens, passwords or preferences. Backups contain everything above; store them encrypted.

## What leaves the instance

- **Web Push:** messages go through the push service of the member's browser (Google, Mozilla, Apple). The content is end-to-end encrypted; the service sees only size and time. Messages name the household, the week and a deadline, never votes, preferences or tokens.
- **E-mail:** through the operator's SMTP server, only to confirmed addresses; same content rules. Invitation and confirmation mails carry their link.
- **AI:** only for households that opt in. A local agent or a configured provider receives the week, diets, appliances, servings, time targets, the allergens of all members combined (without names), titles of liked and proposed recipes, aggregated feedback and the ingredient catalog. Never names, e-mail addresses, votes, comments or IDs of people.
- **URL import:** fetching a recipe page reveals the instance's address to that site.
- **Calendar feeds:** whoever has the secret URL can read dish names of the member's plans.

## Export

- **Account** (*Account → Your data*, `GET /api/v1/me/export`): everything stored about the member as JSON: account with allergens and excluded ingredients, memberships, sessions, passkey names, whether and since when an authenticator app is set up, votes and ballots, absences, favorites, ratings with comments, preferences, notification settings, devices and deliveries, calendar feeds, connected apps, activity. Secrets (hashes, tokens, keys) are left out.
- **Household** (owners and admins, *Manage household → General → Household data*, `GET /api/v1/households/{id}/export`): recipes with all versions, cycles, decisions, plans, shopping lists, pantry, prices, reference prices, own nutrition data and settings; members only with name and role; ratings only as aggregates. No e-mail addresses, votes, comments or preferences of members.

## Deletion

- **Account** (*Account → Delete account*, recent sign-in required): deletes the account with memberships, sessions, passkeys, authenticator app, votes, ratings, preferences, devices, deliveries, calendar feeds and connected apps. Households where the member is the only one are deleted with everything in them. A last owner of a household with other members must hand over ownership first. Shared content (recipes, plans, shopping lists) stays with the household; it keeps an opaque author ID that no longer resolves to a person.
- **Household** (owner, recent sign-in): deletes the household with all its data.
- **Operator:** `gomnom household delete --id … --name …`, `gomnom user disable --email …`.
- Deleted data remains in backups until they are rotated.

## Retention

Sessions expire after 30 days without use (at most 90 days). Confirmation links expire after 24 hours, invitations after their chosen validity. Deliveries, AI jobs, activity entries and old plan versions are kept while the household exists; recipes deleted by members are hidden and removed with the household.
