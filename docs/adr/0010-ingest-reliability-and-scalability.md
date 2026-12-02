# 10. Ingest reliability and scalability

## Status

Accepted

## Context

The client keeps events in an on-disk queue and resends them until it gets a 2xx; the collector is idempotent (ADR 0003). The durable buffer already exists: the server must hold nothing, only store durably or refuse immediately.

## Decision

### Writes

- Synchronous: `202` only after commit. No in-memory queue on the server.
- The validated batch is passed as a single `jsonb` parameter, unpacked with `jsonb_to_recordset`.
- Events and findings in a single statement (CTE with `INSERT … ON CONFLICT DO NOTHING RETURNING`): returned rows are the inserted ones, missing rows are duplicates.
- `synchronous_commit` stays `on`.
- The server never retries a failed write: it answers `503`, retrying is the client's job.

### Connections

- Explicit `database/sql` pool: `SetMaxOpenConns` and `SetMaxIdleConns` equal; `SetConnMaxLifetime(30m)`; `SetConnMaxIdleTime(5m)`.
- Ingest concurrency bounded by a semaphore slightly above the pool size; beyond it, immediate `503`.
- Separate pools and Postgres roles for ingest and reports.
- With several instances, PgBouncer in transaction mode for the application; migrations connect directly to Postgres (ADR 0011).

### Timeouts

Each level below the one containing it:

| Level | Value |
|---|---|
| Client (git-commit-sentinel ADR 0005) | 10 s |
| `http.Server` | `ReadHeaderTimeout` 5 s, `ReadTimeout` 10 s, `WriteTimeout` 15 s, `IdleTimeout` 60 s |
| Request context, from the end of the body | 8 s |
| Transaction (context and role `statement_timeout`) | 5 s |
| `lock_timeout` | 1 s |
| `connect_timeout` (DSN) | 3 s |
| `idle_in_transaction_session_timeout` | 10 s |

Body limited to 2 MiB with `http.MaxBytesReader`. Postgres timeouts are set on the role (`ALTER ROLE … SET`), not only in the application.

### Circuit breaker

- In the Postgres adapter, no library.
- Closed → open after 5 consecutive connection errors; open for a few seconds: `503` without touching the database; half-open: one probe request.
- The open state makes `/readyz` not ready.

### Postgres features

- `LISTEN/NOTIFY` to invalidate the revoked-token cache immediately; periodic polling as a safety net.
- `pg_try_advisory_lock` for retention and migrations: one instance at a time.
- Retention with batched `DELETE`.

### Operations

- Per-token rate limiting with `golang.org/x/time/rate`; beyond the limit, `429`.
- Graceful shutdown on SIGTERM: stop accepting requests, `Shutdown` with 20 s, close the pool.
- `/livez` (process alive), `/readyz` (database reachable, keys loaded, breaker closed).
- Panic recovery middleware: `500`, the process keeps running.
- Migrations as a separate command, run before deployment under an advisory lock.
- Stateless service: scale by adding instances. Keys must be distributed to every instance; only the first one generates them (ADR 0005, ADR 0008).

### Metrics

- Standard library `expvar`, no metrics dependency.
- `/debug/vars` only on a separate internal port: it exposes `cmdline` and `memstats`.
- Counters: accepted, duplicate and rejected events; responses by status code; breaker state; in-flight requests.
- Latencies as bucketed histograms with `expvar.Map` (keys `le_10`, `le_50`, …, `inf`, in milliseconds), to estimate p95 and p99.
- Custom dashboard: polls `/debug/vars` of every instance, stores samples, sums instances and handles counter resets on restart.

## Consequences

- An event acknowledged with `202` is always on disk.
- When the database fails, the server degrades to fast `503`s; events stay in the client queues.
- Reports cannot take connections away from ingest.
- `golang.org/x/time/rate` is one more dependency, from the Go team (ADR 0002).
- Pool size, rate limit and breaker thresholds must be confirmed by load testing.
- No standard metrics format: history and cross-instance aggregation are up to the custom dashboard.
