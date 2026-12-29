# 12. Postgres tests

## Status

Superseded by [0027](0027-postgres-tests-in-ci.md).

## Context

The Postgres adapters and the migrations must be tested against a real database. Of the two available CI systems, one cannot run containers.

## Decision

- Tests of `adapter/postgres` and of the migrations read the DSN from `COLLECTOR_TEST_DSN`.
- When the variable is unset, those tests are skipped with `t.Skip` and a message explaining how to enable them.
- Locally, a script starts Postgres with Podman, runs the tests with `COLLECTOR_TEST_DSN` set and removes the container at the end, even on failure.
- CI runs only the tests that need no database.
- No library to manage containers from tests.

## Consequences

- Zero dependencies for integration tests.
- CI does not cover the Postgres adapters and migrations: they must be run locally before any merge touching them.
- The container lifecycle is owned by the script, not by the tests.
