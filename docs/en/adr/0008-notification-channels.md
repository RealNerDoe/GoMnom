# ADR 0008: Notification channels: Web Push and e-mail

- **Status:** Accepted
- **Date:** 2026-12-02

## Context

Messengers only deliver hints and links; voting and all decisions happen in the PWA. Candidates were Web Push, e-mail, Telegram, Slack, Matrix, ntfy, generic webhooks, Signal, WhatsApp and Threema.

## Decision

- Only **Web Push** (VAPID, from the PWA, no third-party account) and **e-mail** (SMTP of the operator) are implemented.
- Delivery goes through the transactional outbox with a dedupe key; a failing channel never blocks voting or finalization.
- Messages contain no preferences, dietary data or tokens. Links are plain deep links into the PWA; they never authenticate.
- E-mail addresses are verified before they receive notifications.
- Rejected for now: Signal (no official bot API; only through an unofficial gateway with its own phone number and maintenance risk), WhatsApp (business account, template approval, per-message cost), Threema (paid gateway). Telegram, Slack, Matrix, ntfy and webhooks are technically feasible and can be added later behind the same sender interface.

## Consequences

- iOS and iPadOS show push notifications only for a PWA added to the home screen; e-mail is the fallback.
