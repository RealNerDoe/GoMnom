# Security policy

## Reporting a vulnerability

Please **do not open a public issue**. Report vulnerabilities privately via GitHub: *Security → Report a vulnerability* in this repository. You will get an answer within a week.

Include affected versions, steps to reproduce and the impact you expect. Coordinated disclosure is appreciated; we will credit you unless you prefer otherwise.

## Supported versions

Security fixes go into the latest minor version of 1.x (for example 1.2.x when 1.2 is current); older minor versions are not patched. Upgrading within 1.x keeps your data, because migrations only move forward and run automatically.

Until 1.0.0 is released, only the latest release candidate receives fixes. The `edge` image follows the development branch and is not meant for production.

## Scope notes

GoMnom is self-hosted. Operators are responsible for TLS (e.g. the bundled Caddy profile), backups and keeping the image up to date. The metrics listener (`GOMNOM_METRICS_LISTEN_ADDR`) must not be exposed publicly.
