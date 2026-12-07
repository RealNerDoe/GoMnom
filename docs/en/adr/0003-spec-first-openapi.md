# ADR 0003: Spec-first OpenAPI with code generation

- **Status:** Accepted
- **Date:** 2026-12-02

## Context

The API is the product's main interface: the PWA, a local AI agent and third-party clients all use it. Hand-written servers and clients drift apart from documentation.

## Decision

- `api/openapi.yaml` (OpenAPI 3.1) is written first and is binding.
- Go server code is generated with **oapi-codegen v2** (`std-http-server`, `strict-server`, `models`) into `internal/httpapi/api.gen.go`, on top of the standard library `http.ServeMux`. The tool is pinned in `go.mod` (`go tool oapi-codegen`).
- TypeScript types are generated with **openapi-typescript** into `web/src/api/schema.d.ts`; the PWA calls the API through **openapi-fetch**.
- Generated files are committed. CI regenerates them and fails on any difference.
- The spec is linted with Redocly CLI (`recommended` rules). Every operation declares `security` explicitly; public endpoints use `security: []`.
- oapi-codegen supports OpenAPI 3.1 only partially. The spec therefore sticks to a conservative subset (no multi-type unions apart from `[T, "null"]`, discriminated unions with `oneOf` + `const` only where needed). If a feature is missing, an overlay can downgrade the document to 3.0 for generation.
- Errors are RFC 9457 Problem Details with type URIs `urn:gomnom:problem:<slug>`. 404 and 405 below `/api/` are converted to problems, so API clients never receive HTML or plain text.
- Request validation lives in domain code and is covered by contract tests rather than a generic validation middleware.

## Consequences

- An API change is always a spec change first, followed by `make generate web-gen`.
- The served document is available at `/api/v1/openapi.yaml` for agents and integrations.
