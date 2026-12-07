# ADR 0005: License, SPDX headers and content licenses

- **Status:** Accepted
- **Date:** 2026-12-02

## Decision

- The code is licensed under the **Mozilla Public License 2.0**. Its file-level copyleft keeps changes to GoMnom files open while allowing combination with code under other licenses.
- Every source file starts with an SPDX identifier comment: `SPDX-License-Identifier: MPL-2.0` (Go, TypeScript, Vue, JavaScript, SQL, YAML, CSS, shell, Dockerfile, Makefile, HTML). Exceptions: JSON files (no comments), generated files, binary assets and Markdown documentation, which are covered by the repository license.
- Copyright notice: "Copyright The GoMnom Authors" in the README. No per-file copyright lines.
- Contributions use the Developer Certificate of Origin (`git commit -s`); there is no CLA.
- **Seed recipes** shipped with GoMnom are written for the project and released under **CC0 1.0**, so households can reuse and modify them freely. Recipes from third-party websites are never committed.
- **Dependencies** must be compatible with MPL-2.0 (MIT, BSD, Apache-2.0, ISC, MPL). GPL/AGPL components may only be used as separately operated services, never linked.
- Container images carry `org.opencontainers.image.licenses=MPL-2.0` and `org.opencontainers.image.source`, plus an SBOM listing third-party licenses.
