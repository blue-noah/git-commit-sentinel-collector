# 14. Deployment

## Status

Accepted

## Context

The collector runs as a single instance on a Linux machine, under a user without root privileges. An existing Apache, shared with other services, terminates TLS and acts as reverse proxy.

## Decision

### Process

- Static binary (`CGO_ENABLED=0`), no system dependencies.
- systemd user service (`systemctl --user`), `Restart=on-failure`, `TimeoutStopSec=30`. Requires lingering for the service user (`loginctl enable-linger`), enabled once by an administrator.
- Layout in the service user's home:
  - `~/collector/bin/`: `collector`, `collector-admin`;
  - `~/collector/collector.env`: permissions `0600`, systemd `EnvironmentFile` (ADR 0013);
  - `~/collector/keys/`: permissions `0700`, keys `0400` (ADR 0005, ADR 0008).
- `slog` JSON logs on stdout, into the user journal.

### Network

- The collector listens on `127.0.0.1:18473`; the internal port `127.0.0.1:18474` is not exposed by Apache.
- Apache publishes the service under `/git-commit-sentinel-collector/` and strips the prefix:

  ```apache
  ProxyPass        /git-commit-sentinel-collector/ http://127.0.0.1:18473/ timeout=15
  ProxyPassReverse /git-commit-sentinel-collector/ http://127.0.0.1:18473/
  <Location /git-commit-sentinel-collector/>
    LimitRequestBody 4194304
  </Location>
  ```

- Apache's body limit is above the collector's 2 MiB, so an oversized batch reaches the collector and is recorded as rejected (ADR 0006).
- Client endpoint: `https://<host>/git-commit-sentinel-collector/v1/tenants/{tenant}/events`.
- The HTML reports page uses relative links only.
- Apache's log format does not include the `Authorization` header.

### Deployment sequence

1. Copy the new binaries.
2. `collector migrate`.
3. `systemctl --user restart collector`.
4. Check `/readyz`.

### Postgres

- Version 15 or later.
- Three roles, created by a DBA: `collector_ingest` (ADR 0010 timeouts on the role), `collector_reports`, `collector_migrate` (owner of the schema `git_commit_sentinel_collector`, ADR 0025).

## Consequences

- Simple deployment: copy a file and restart.
- During the restart the service is unavailable for a few seconds; clients re-queue.
- Backups are an infrastructure concern. The `~/collector/keys/` directory must be included, separately from the database backup.
- The collector ignores the publishing prefix: routes and tests stay on `/v1/`.
- To check with the administrators: user lingering, Postgres version, role creation, ports 18473 and 18474 free (`ss -ltn`).
