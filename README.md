<p align="center">
  <img src="assets/brand/logo-text-readme.png" alt="GoMnom" width="320">
</p>

# GoMnom

Self-hosted, collaborative meal planning for households.

GoMnom runs the weekly cycle of a household: recipe suggestions, a shared vote with fair tie-breaking, a meal plan with batch cooking, a shopping list and ratings that improve the next suggestions. The PWA is the main interface; notifications arrive via Web Push or e-mail. AI is optional and replaceable: it may suggest recipes but never decides votes, permissions or shopping quantities.

> **Status:** release candidate `1.0.0-rc1`. Usable; expect small changes until `1.0.0`. What is covered: [docs/implementation-status.md](docs/implementation-status.md). Further changes are proposed as ADRs ([docs/en/adr](docs/en/adr)).

- Go · SQLite · Vue 3 PWA · one container (linux/amd64, linux/arm64; runs on a Raspberry Pi)
- API-first: REST `/api/v1`, described by [OpenAPI 3.1](api/openapi.yaml)
- No cloud service required: no external database, messenger or AI account

## Documentation

- 🇬🇧 [docs/en/README.md](docs/en/README.md): architecture, configuration, operation, development
- 🇩🇪 [docs/de/README.md](docs/de/README.md): Architektur, Konfiguration, Betrieb, Entwicklung
- Quick start: [docs/en/quickstart.md](docs/en/quickstart.md) · [docs/de/quickstart.md](docs/de/quickstart.md)
- Operations: [docs/en/operations.md](docs/en/operations.md) · [docs/de/operations.md](docs/de/operations.md)
- Privacy: [docs/en/privacy.md](docs/en/privacy.md) · [docs/de/privacy.md](docs/de/privacy.md)
- Accessibility: [docs/en/accessibility.md](docs/en/accessibility.md) · [docs/de/accessibility.md](docs/de/accessibility.md)
- Architecture decisions: [docs/en/adr](docs/en/adr) · [docs/de/adr](docs/de/adr)

## Quick start

Try it locally with a mail catcher in five minutes: [docs/en/quickstart.md](docs/en/quickstart.md) · [docs/de/quickstart.md](docs/de/quickstart.md). For a real installation with a domain and HTTPS: [operations](docs/en/operations.md).

Images: `nerdoe/gomnom` (Docker Hub) and `ghcr.io/realnerdoe/gomnom`, releases and `edge`; GHCR also has `sha-…` builds.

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
