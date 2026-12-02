# 19. Retention job

## Status

Accepted

## Context

ADR 0007 sets retention: 12 months for `event`, 90 days for `rejected_event`. A mechanism must enforce it without blocking ingest. The service runs as a single instance (ADR 0014).

## Decision

- A goroutine in the service with an hourly ticker.
- Each run takes `pg_try_advisory_lock`; if it does not get it, it skips the round.
- `DELETE` in batches of 5000 rows until none are left; `finding` rows follow through `ON DELETE CASCADE`.
- Uses the ingest pool, one connection at a time.
- In `/debug/vars`: deleted rows per table, time of the last run, outcome.
- Manual command: `collector-admin retention run`.

## Consequences

- No external timer or Postgres extension to configure.
- Transactions stay small: ingest is not blocked.
- A failed run is repeated at the next round.
