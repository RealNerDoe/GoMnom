# ADR 0007: Delivery in phases and image publishing

- **Status:** Accepted
- **Date:** 2026-12-02

## Decision

- The complete planned scope is built; there is no reduced MVP. The risk of a long road to 1.0 is limited by a strict order of phases (0 foundation · 1 identity and households · 2 recipes and catalog · 3 cycle and voting · 4 planning and calendar · 5 shopping and pantry · 6 AI · 7 notifications · 8 ratings and recommendations · 9 hardening and 1.0).
- Each phase is a vertical increment (API, logic, storage, PWA screen, tests) and ends with a pre-release `0.N.0`.
- Features that only pay off with real data (e.g. the recommendation mix) ship behind per-household switches.
- Generic abstractions follow the first working concrete implementation, not the other way round.
- Progress is tracked in `docs/implementation-status.md`.
- **Images** are built once per commit for amd64 and arm64 and pushed with SBOM and provenance. GHCR receives every `canon` build (`edge`, `sha-…`) and all releases; Docker Hub receives release tags and `edge`.
