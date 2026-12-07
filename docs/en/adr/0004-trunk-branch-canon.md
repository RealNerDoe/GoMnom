# ADR 0004: Trunk branch `canon` and releases

- **Status:** Accepted
- **Date:** 2026-12-02

## Context

There is a single supported release line. Long-lived version branches would add maintenance without benefit.

## Decision

- **`canon`** is the only long-lived branch and the default branch ("canonical": the authoritative state).
- Work happens on short-lived branches (`feat/…`, `fix/…`, `docs/…`, `chore/…`) merged through pull requests after green CI.
- **Releases are signed tags** on `canon` without a `v` prefix: `0.3.0`, `1.0.0-rc1`, `1.0.0`.
- Every push to `canon` publishes `ghcr.io/realnerdoe/gomnom:edge` and `:sha-<commit>` for testing, and `nerdoe/gomnom:edge` on Docker Hub.
- A release tag publishes `X.Y.Z`, `X.Y`, `X` (from 1.0 on) and `latest` to GHCR and Docker Hub; pre-releases only get their exact tag.
- A maintenance branch is created from a tag only when a fix for an older line is really needed.

## Consequences

- No version branches to switch or retarget.
- Users who want stability follow a version tag; `edge` is for testing only.
