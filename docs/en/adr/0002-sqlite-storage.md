# ADR 0002: SQLite storage with writer and reader pools

- **Status:** Accepted
- **Date:** 2026-12-02

## Context

GoMnom is self-hosted, often on small machines such as a Raspberry Pi, and must not require an external database. Correctness matters more than throughput: votes, finalizations and job leases must happen exactly once, also across restarts.

## Decision

- **SQLite** via the pure-Go driver `modernc.org/sqlite` (no cgo, static binary, easy cross-compilation for arm64).
- Pragmas: `journal_mode=WAL`, `foreign_keys=ON`, `busy_timeout=10000`, `synchronous=NORMAL`; tables use `STRICT`.
- **Two pools on one file:** a writer with exactly one connection that starts every transaction with `BEGIN IMMEDIATE`, and a reader pool (2–8 connections) with `query_only=1`. A single writer serializes all writes in the process and avoids lock upgrades; WAL lets reads run in parallel without blocking writes.
- **No network I/O inside write transactions.** External effects (notifications, provider calls) go through a transactional outbox and run afterwards.
- **Exactly once through constraints**, not locks: state transitions are compare-and-set updates (`UPDATE … WHERE status = ?`), decisions have unique keys, so a retry reads the stored result instead of repeating it.
- **Migrations:** an embedded, ordered set `NNNN_name.sql`, applied by a small own runner. Each applied migration is stored with a SHA-256 checksum; a changed or missing migration and a database newer than the binary stop the start. Before migrating an existing database, a backup is written. Migrations that rebuild tables start with `-- gomnom:no-foreign-keys`; they run with enforcement disabled (it cannot be changed inside a transaction) and must pass `PRAGMA foreign_key_check` before commit.
- **Backups** use `VACUUM INTO` (consistent while running, mode 0600). Restore validates integrity and schema version and keeps the replaced file.
- **One process per database**, enforced by an advisory `flock` on `<db>.lock`. Migrate and restore take the same lock.

## Consequences

- Horizontal scaling is not possible; it is not a goal.
- In-memory databases are not supported (the two pools would see different databases); tests use temporary files.
- Writers must keep transactions short.
