# Contributing

Thanks for your interest in GoMnom!

## Workflow

- `canon` is the trunk branch. Create a branch (`feat/…`, `fix/…`, `docs/…`) and open a pull request against `canon`.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/) in English, e.g. `feat(voting): add runoff ballots`.
- CI must be green: Go tests (race detector), golangci-lint, govulncheck, frontend lint/typecheck/tests, OpenAPI lint, generated-code drift and Playwright e2e.
- Architecture decisions are recorded as ADRs in `docs/en/adr` and `docs/de/adr`.

## Developer Certificate of Origin

Contributions are accepted under the [DCO](https://developercertificate.org/). Sign off every commit:

```bash
git commit -s -m "fix(api): …"
```

By signing off you certify that you wrote the change or have the right to submit it under the project license. There is no CLA: contributions are licensed inbound under the same license as the project (MPL-2.0).

## Code conventions

- Every source file starts with `SPDX-License-Identifier: MPL-2.0` (ADR 0005).
- The API contract (`api/openapi.yaml`) is changed first; regenerate with `make generate web-gen`.
- No `v-html`, no inline scripts or styles (strict CSP).
- AI output and imported recipes are untrusted data and are validated by the core.

## Local setup

Only Docker with buildx is needed. `make help` lists all tasks; `make check` runs what CI runs (except e2e and the multi-arch image).
