# 16. Testing

## Status

Accepted

## Context

We want tests that prove behaviour, not just that code runs, with coverage as close to 100% as possible.

## Decision

### Style

- Standard library `testing` and `httptest` only.
- Table-driven tests; every case has a BDD name in `t.Run`: `given … when … then …`.

### Kinds

- Unit tests on `entity` and `usecase`, with in-memory fakes of the ports.
- Contract tests: entity validation against the copied schema (ADR 0009).
- HTTP tests with `httptest`: ADR 0006 status codes, tenant in the path, body limit, `429`.
- JWT tests with test keys: tampered signature, `alg` other than EdDSA, unknown `kid`, expired, revoked, unregistered `jti`, `source` different from `tool.name`.
- Native fuzzing of batch decoding, JWT parsing, email normalization.
- Concurrency: the same `event_id` sent in parallel yields a single row.
- Golden tests on the HTML reports page.
- Benchmarks on the ingest path.
- Local only, with Postgres (ADR 0012): adapters, migrations, fault injection (database down, `pg_sleep`, missing or mismatching key file), end-to-end with the real binaries.

### Coverage

- `entity` and `usecase`: 100%.
- Total in CI, excluding `adapter/postgres` and the `cmd/` wiring: at least 95%.
- `adapter/postgres`: measured locally.

### Mutation testing

- gremlins, pinned version, on every PR, limited to `entity` and `usecase`.
- The PR fails if efficacy (killed mutants / covered mutants) drops below 90%.
- The job has a timeout. If it takes longer than 10 minutes, it is limited to the changed packages.

## Consequences

- Coverage measures executed code; gremlins measures whether the tests notice when it changes.
- gremlins is `0.x`: options can change between minors, hence the pinned version.
