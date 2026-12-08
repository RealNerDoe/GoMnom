# ADR 0016: Two-factor authentication

- **Status:** Accepted
- **Date:** 2026-12-08

## Context

GoMnom has three ways to sign in (ADR 0009): passkeys as the default, passwords as the fallback and optional OIDC. Recovery codes cover emergencies.

- A **passkey** is already a strong factor: it is bound to the device, cannot be phished and usually requires a fingerprint, face or PIN.
- With **OIDC**, the operator's identity provider decides on further factors.
- A **password** alone is the weak path. It can be reused, guessed or phished. Yet owners and admins, who manage members, tokens and AI apps, often sign in with a password, for example on devices without passkey support.

With many households on one instance (ADR 0014), a taken-over account weighs more. A second factor for password sign-in is missing.

## Decision

### What counts as a second factor

- **TOTP** (RFC 6238, 6 digits, 30 seconds, SHA-1 for compatibility with common authenticator apps). At most one TOTP device per account.
- **A passkey** of the account, as the second step after the password.
- **A recovery code**, single use, as before.
- **Not** offered are SMS and codes by e-mail: SMS is easy to redirect, and codes by e-mail do not protect when the mailbox is taken over. Mail scanners and link previews are another reason (ADR 0009, no magic links).

### When the second factor is required

- **Password sign-in** of an account with a confirmed TOTP: always. A passkey alone does not make the password sign-in two-step, so existing accounts do not change their behaviour unasked; once TOTP is set up, a passkey of the account is accepted as the second step.
- **Passkey sign-in:** never. The passkey covers both factors.
- **OIDC sign-in:** never. That is the identity provider's job.
- **Sign-in with a recovery code:** never. The code replaces both factors, works only once and is meant for the case that passkey and authenticator are missing.
- **Fresh sign-in for critical actions** (`/auth/reauthenticate`): confirming with a password also needs the second factor.

### Sign-in flow

1. `POST /auth/password-login` checks the password. If a second factor is set up, the server answers `401` with the problem type `second-factor-required`. The answer contains a **pending sign-in** (token, stored only as a hash, valid for five minutes, bound to the account) and the available factors.
2. The PWA asks for the code or the passkey and sends it with the token to `POST /auth/second-factor`.
3. Only then is the session created. Before that there is no cookie and no access.

- At most five attempts per pending sign-in, after which it is invalid. The existing sign-in rate limit per account and per address applies as well.
- A TOTP code is valid in the current time step and in one step before and after. The last used time step is stored; **the same code is never accepted twice**.
- The answer to a wrong password does not differ by whether a second factor is set up. Without knowing the password, nobody learns whether an account uses 2FA.

### Setting up and removing

- Under *Account* → *Security*. Setting up and removing require a **fresh sign-in**.
- When setting up, the server creates the secret. The PWA shows it as a QR code (generated locally, no external service) and as text. It only becomes active once a valid code is confirmed.
- If the account has no recovery codes yet, ten are created during setup and shown once.
- Setting up and removing are recorded in the activity log and trigger an e-mail to the person (if SMTP is set up).
- **Operators** can reset a lost second factor only through the CLI: `gomnom user reset-2fa --email …`. This is logged, and the person gets an e-mail. Maintainers (ADR 0014) deliberately cannot do this, for the same reason they cannot set passwords.

### Requiring it for accounts

- New setting **`GOMNOM_REQUIRE_2FA`**: `off` (default), `managers` (owners and admins in at least one household) or `all`.
- The requirement is met if the account has **a confirmed TOTP** or **no password** (passkey or OIDC only): then there is no weak password path left. An account with a password and only a passkey still needs TOTP, because its password sign-in would otherwise stay single-step.
- Whoever does not meet it only reaches the setup page after signing in. Until then the session only allows that page, signing out and reading the own account; all other calls answer `403` with `second-factor-setup-required`.
- The requirement is checked on **every request** against the current state, so it applies to running sessions at once: when the operator switches it on, when someone becomes owner or admin, or when TOTP is removed.
- Households cannot set the requirement themselves. An account can be in several households, and a household should not set rules for the whole account.

### Storage

- New table `totp_credentials`: account, encrypted secret, last used time step, created at, confirmed at.
- The TOTP secret cannot be hashed, because the server needs it to verify codes. It is encrypted with **AES-256-GCM**. The key comes from **`GOMNOM_TOTP_KEY`** (better `GOMNOM_TOTP_KEY_FILE`). If it is missing, GoMnom creates one on first start and stores it in the database, like the VAPID key. That then does not protect against a stolen database or backup; the docs therefore recommend a key kept separately.
- Changing the key invalidates all TOTP setups. Those affected sign in with a passkey or a recovery code and set up TOTP again. GoMnom reports at startup if TOTP setups cannot be read with the current key.
- Pending sign-ins are cleaned up regularly like other short-lived entries.
- The account's data export states whether and since when TOTP is set up, never the secret.

## Consequences

- Password sign-ins can be protected with a second factor. People using passkeys or OIDC notice nothing.
- Operators can require 2FA for owners and admins or for everyone without bothering passkey users.
- Password sign-in becomes a two-step flow. The PWA, the sign-in E2E tests and the docs (*getting started*, [roles](../roles.md), [privacy](../privacy.md), [operations](../operations.md)) must reflect that.
- New attack surface: pending sign-ins, code replay, the CLI reset and the encryption of the secrets. They need tests and belong in every security review.
- A new migration for `totp_credentials` and the pending sign-ins. Existing tables do not change.
- The maintainer area (ADR 0014) uses the same TOTP verification, but its own tables and its own secrets.
