# Security policy

## Reporting a vulnerability

Please **do not open a public issue**. Report vulnerabilities privately via GitHub: *Security → Report a vulnerability* in this repository. You will get an answer within a week.

Include affected versions, steps to reproduce and the impact you expect. Coordinated disclosure is appreciated; we will credit you unless you prefer otherwise.

## Supported versions

Until 1.0.0, only the latest release and the `edge` image receive fixes.

## Scope notes

GoMnom is self-hosted. Operators are responsible for TLS (e.g. the bundled Caddy profile), backups and keeping the image up to date. The metrics listener (`GOMNOM_METRICS_LISTEN_ADDR`) must not be exposed publicly.
