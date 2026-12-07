# ADR 0001: Names and conventions

- **Status:** Accepted
- **Date:** 2026-12-02

## Context

Early planning documents used several working names. Tooling, configuration and images need one consistent set of identifiers before the first release, and some registries impose their own rules (GHCR requires lowercase image names).

## Decision

| Item                         | Value                                                        |
| ---------------------------- | ------------------------------------------------------------ |
| Project name                 | GoMnom                                                       |
| Go module                    | `github.com/RealNerDoe/GoMnom` (spelled like the repository) |
| Binary and command directory | `gomnom`, `cmd/gomnom/`                                      |
| Configuration prefix         | `GOMNOM_`                                                    |
| Database file                | `/data/gomnom.db` in the container                           |
| Images                       | `ghcr.io/realnerdoe/gomnom`, `nerdoe/gomnom` (Docker Hub)    |
| Session cookie (later)       | `__Host-gomnom_session`                                      |
| Agent token prefix (later)   | `gmn_` (makes leaked tokens detectable by secret scanners)   |
| Problem type URIs            | `urn:gomnom:problem:<slug>`                                  |

Code, comments, identifiers and commit messages are English; commits follow Conventional Commits. User-facing texts exist in German and English. Documentation: an English root README plus `docs/en` and `docs/de` with identical structure.

## Consequences

- Image names in workflows and Compose are written in lowercase explicitly instead of deriving them from the repository name.
- The mixed-case module path is valid; Go's module proxy escapes it internally.
