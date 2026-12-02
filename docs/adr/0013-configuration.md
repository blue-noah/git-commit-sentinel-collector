# 13. Configuration

## Status

Accepted

## Context

The service must run the same way locally, in containers and under systemd, with no configuration library. Some values are secrets (DSNs with passwords).

## Decision

- Environment variables only, read with `os.Getenv`.
- DSNs also accept a `_FILE` variant: the path of a file holding the value.
- Full validation at startup: a missing or invalid variable stops the process with a message naming it.
- The effective configuration is logged at startup, with secrets masked. A DSN never appears in logs.
- Server and CLI read the same variables for database and keys.
- Durations in Go format (`5m`, `2160h`), parsed with `time.ParseDuration`.

| Variable | Default | Notes |
|---|---|---|
| `COLLECTOR_DB_DSN` / `_FILE` | required | ingest pool |
| `COLLECTOR_DB_REPORTS_DSN` / `_FILE` | required | reports pool, dedicated role |
| `COLLECTOR_DB_MIGRATE_DSN` / `_FILE` | — | `collector migrate` only, direct connection |
| `COLLECTOR_KEYS_DIR` | required | pseudonymization and signing keys |
| `COLLECTOR_LISTEN_ADDR` | `127.0.0.1:18473` | ingest and reports, behind the reverse proxy |
| `COLLECTOR_INTERNAL_ADDR` | `127.0.0.1:18474` | `/debug/vars`, `/livez`, `/readyz` |
| `COLLECTOR_JWT_ISSUER` | required | expected `iss`, written by the CLI |
| `COLLECTOR_JWT_AUDIENCE` | required | expected `aud`, written by the CLI |
| `COLLECTOR_DB_MAX_CONNS` | `10` | ingest pool; the semaphore is derived from it |
| `COLLECTOR_DB_REPORTS_MAX_CONNS` | `5` | reports pool |
| `COLLECTOR_RATE_LIMIT` | `100/s`, burst `500` | per token |
| `COLLECTOR_TS_FUTURE_TOLERANCE` | `5m` | ADR 0007 |
| `COLLECTOR_TS_MAX_AGE` | `2160h` | ADR 0007 |
| `COLLECTOR_LOG_LEVEL` | `info` | `slog` |

Fixed in code: timeouts (ADR 0010), 2 MiB body limit, circuit breaker threshold, retention (ADR 0007).

## Consequences

- No configuration dependency.
- A configuration error surfaces at startup, never while serving.
- Retention changes only through a code change, consistent with the privacy notice.
- The rate limit protects per token, it is not a capacity limit: the `429` counter in `/debug/vars` shows whether it triggers.
