# 27. Postgres tests in CI

## Status

Accepted. Supersedes [0012](0012-postgres-tests.md).

## Context

The Postgres adapters and the migrations ran only locally, on one version. Version 15 is the oldest supported (ADR 0014) and was not tested at all. GitHub Actions can run Postgres as a service container.

## Decision

- Tests of `adapter/postgres` and of the migrations read the DSN from `COLLECTOR_TEST_DSN`; without it they are skipped with `t.Skip` and a message explaining how to enable them.
- GitHub Actions runs them in the `postgres` job, on PostgreSQL 15 (the oldest supported), 17 (the one used locally) and the latest major. The job fails if they were skipped.
- Locally, `scripts/test-postgres.sh` starts Postgres with Podman, runs the tests and removes the container at the end, even on failure. `COLLECTOR_TEST_PG_IMAGE` picks another image.
- A CI that cannot run containers runs only the tests that need no database.
- No library to manage containers from tests.

## Consequences

- Every PR checks the SQL against the oldest and the newest supported versions.
- Supporting a newer major means adding it to the matrix; dropping 15 means changing ADR 0014 and the matrix together.
- The container lifecycle is owned by CI or by the script, not by the tests.
