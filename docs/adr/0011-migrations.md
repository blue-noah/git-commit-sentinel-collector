# 11. Migrations

## Status

Accepted

## Context

The database schema must evolve repeatably, with several instances possibly starting together. `dbmate` is written in Go, has several active maintainers, an MIT license and uses the same driver as the service (`lib/pq`); it supports embedded migrations, a Postgres lock and one transaction per migration.

## Decision

- `dbmate` used as a library by the `collector migrate` command.
- Numbered SQL files in `migrations/`, embedded in the binary with `go:embed`.
- Migration lock enabled, strict mode.
- Each migration in a transaction; `transaction:false` only where Postgres requires it (e.g. `CREATE INDEX CONCURRENTLY`).
- Forward only: `migrate:down` sections stay empty. A mistake is fixed with a new migration.
- `collector migrate` runs before deployment, with a direct connection to Postgres (not through PgBouncer in transaction mode, which does not hold the lock).
- On startup the server checks that no migration is pending, otherwise it does not start.
- Compatibility rule: add first, remove later. A new column starts nullable; constraints and removals come in a later migration, after deploying code that no longer depends on the old shape.
- In CI, a check rejects changes to migration files already on `main`.

## Consequences

- No extra runtime in deployment: migrations ship with the binary.
- `dbmate` does not checksum applied files: the CI check is the safeguard.
- A migration may make the service briefly unavailable: clients re-queue, no event is lost.
