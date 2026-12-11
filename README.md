<p align="center">
  <img src="assets/brand/logo-text-readme.png" alt="GoMnom" width="320">
</p>

# GoMnom

Self-hosted, collaborative meal planning for households.

GoMnom runs the weekly cycle of a household: recipe suggestions, a shared vote with fair tie-breaking, a meal plan with batch cooking, a shopping list and ratings that improve the next suggestions. The PWA is the main interface; notifications arrive via Web Push or e-mail. AI is optional and replaceable: it may suggest recipes but never decides votes, permissions or shopping quantities.

> **Status:** release candidate `1.0.0-rc10`. Usable; expect small changes until `1.0.0`. What is covered: [docs/implementation-status.md](docs/implementation-status.md). Further changes are proposed as ADRs ([docs/en/adr](docs/en/adr)).

- Go · SQLite · Vue 3 PWA · one container (linux/amd64, linux/arm64; runs on a Raspberry Pi)
- API-first: REST `/api/v1`, described by [OpenAPI 3.1](api/openapi.yaml)
- No cloud service required: no external database, messenger or AI account

## Documentation

| Topic                                                                               | English                                                | Deutsch                                      |
| ----------------------------------------------------------------------------------- | ------------------------------------------------------ | -------------------------------------------- |
| Architecture, configuration, features, CLI, API, development                        | [docs/en/README.md](docs/en/README.md)                 | [docs/de/README.md](docs/de/README.md)       |
| Getting started: a tour of the app, with screenshots                                | [getting started](docs/en/getting-started.md)          | [Erste Schritte](docs/de/getting-started.md) |
| Connect AI apps: ChatGPT, Claude, Claude Code (MCP)                                 | [AI apps](docs/en/ai-apps.md)                          | [KI-Apps](docs/de/ai-apps.md)                |
| Quick start (local, with a mail catcher)                                            | [quickstart](docs/en/quickstart.md)                    | [Schnellstart](docs/de/quickstart.md)        |
| Operations: Compose, reverse proxy (Caddy, nginx/Plesk), secrets, backups, upgrades | [operations](docs/en/operations.md)                    | [Betrieb](docs/de/operations.md)             |
| Roles and permissions                                                               | [roles](docs/en/roles.md)                              | [Rollen](docs/de/roles.md)                   |
| Privacy: what is stored, export, deletion                                           | [privacy](docs/en/privacy.md)                          | [Datenschutz](docs/de/privacy.md)            |
| Accessibility                                                                       | [accessibility](docs/en/accessibility.md)              | [Barrierefreiheit](docs/de/accessibility.md) |
| Architecture decisions (ADRs)                                                       | [docs/en/adr](docs/en/adr)                             | [docs/de/adr](docs/de/adr)                   |
| What is covered, by phase                                                           | [implementation-status](docs/implementation-status.md) | –                                            |

## Quick start

Try it locally with a mail catcher in five minutes: [docs/en/quickstart.md](docs/en/quickstart.md) · [docs/de/quickstart.md](docs/de/quickstart.md). For a real installation with a domain and HTTPS: [operations](docs/en/operations.md).

Images: `nerdoe/gomnom` (Docker Hub) and `ghcr.io/realnerdoe/gomnom`, releases and `edge`; GHCR also has `sha-…` builds.

## Project structure

| Path                                    | Content                                                                                      |
| --------------------------------------- | -------------------------------------------------------------------------------------------- |
| `cmd/gomnom`                            | Entry point: server and operator CLI                                                         |
| `internal/`                             | Domain logic, service layer, storage (SQLite), HTTP API, planner, ranking, notifications, AI |
| `api/`                                  | OpenAPI 3.1 contract; server code is generated from it                                       |
| `web/`                                  | Vue 3 PWA, embedded into the binary at build time                                            |
| `seed/`                                 | Built-in ingredient catalog and starter recipes (CC0)                                        |
| `skills/`                               | Skill for local AI agents (`meal-planning`)                                                  |
| `deploy/`, `compose.yaml`, `Dockerfile` | Container image and Compose setup with optional Caddy                                        |
| `scripts/`, `Makefile`, `.github/`      | Checks, e2e and upgrade tests, CI and Docker Hub publishing                                  |
| `docs/`                                 | Documentation (en/de) and ADRs                                                               |

## Development

Only Docker (with buildx) is required; Go and Node run in containers.

```bash
make help       # all targets
make check      # tests, linters, contract drift
make e2e        # browser tests against the built image
```

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Mozilla Public License 2.0](LICENSE). Copyright The GoMnom Authors.

Built-in data in [`seed/`](seed/LICENSE): catalog and recipes CC0 1.0; nutrition values from USDA FoodData Central (public domain) and the Bundeslebensmittelschlüssel 4.0, Max Rubner-Institut (CC BY 4.0, DOI [10.25826/Data20251217-134202-0](https://doi.org/10.25826/Data20251217-134202-0)).
