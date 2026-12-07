# ADR 0009: Authentication

- **Status:** Accepted
- **Date:** 2026-12-02

## Decision

- Members authenticate against GoMnom itself (accounts in the database), never through a messenger identity.
- **Passkeys (WebAuthn)** are the default sign-in; several per account. **Passwords** (Argon2id) are the fallback. **OIDC** (authorization code with PKCE) is optional for operators with their own identity provider; accounts are linked only explicitly by a signed-in user, never automatically by e-mail address.
- Sessions use a `__Host-` cookie (`Secure`, `HttpOnly`, `SameSite=Lax` so deep links from notifications work), rotate on sign-in and role changes and slide for up to 30 days on own devices. Sensitive actions require recent re-authentication.
- Cookie-authenticated writes require a CSRF header token and a same-origin check. Requests with bearer tokens never accept cookies (separate middleware).
- The first owner is created with the CLI only; there is no web setup wizard and no public self-registration by default.
- **No magic sign-in links** in notifications: link previews in messengers and mail scanners fetch links automatically and would consume one-time tokens.
- **No voting inside messengers**: it would turn messenger identities into authorization.
- Agent and integration clients use scoped, household-bound bearer tokens (prefix `gmn_`, only a hash is stored, revocable, expiring).
