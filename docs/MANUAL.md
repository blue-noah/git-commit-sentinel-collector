# Manual

How to install, run and integrate the collector. Why it's built this way:
[docs/adr](adr).

- [How it works](#how-it-works)
- [Try it locally](#try-it-locally)
- [Install](#install)
- [Upgrade](#upgrade)
- [Configuration](#configuration)
- [Tenants and tokens](#tenants-and-tokens)
- [Connect git-commit-sentinel](#connect-git-commit-sentinel)
- [Ingest API](#ingest-api)
- [Dashboard](#dashboard)
- [Personal data](#personal-data)
- [Keys](#keys)
- [Retention](#retention)
- [Monitoring](#monitoring)
- [Troubleshooting](#troubleshooting)
- [Tests](#tests)

## How it works

Clients (the git-commit-sentinel hook, server-side checks) POST batches of
events to their tenant's endpoint with a bearer token. The collector checks
the token, validates each event, replaces the author's email according to
the tenant's identity policy and stores the batch in PostgreSQL in one
transaction. It answers `202` only after the commit.

Two binaries:

- `collector`: the server (`serve`) and the database migrations (`migrate`).
- `collector-admin`: tenants, tokens, keys, personal data requests,
  retention.

Both read the same environment variables (see [Configuration](#configuration)).

## Try it locally

PostgreSQL and the collector in one Podman pod, described with Kubernetes
manifests ([`deploy/demo/collector-demo.yaml`](../deploy/demo/collector-demo.yaml)):

```sh
scripts/demo.zsh up       # build the image, start the pod, create tenant "demo", then hook-token
scripts/demo.zsh hook-token   # export a working hook token in ~/.zshenv.secrets
scripts/demo.zsh show     # up, send 400 plausible events (show N for more), open the dashboard
scripts/demo.zsh token    # issue an ingest token for tenant "demo"
scripts/demo.zsh reports-token   # issue a dashboard token for tenant "demo"
scripts/demo.zsh down     # stop; data, keys and credentials stay on the named volumes
scripts/demo.zsh reset    # delete everything
```

The API answers on `http://127.0.0.1:18473/v1/tenants/demo/events`, metrics
on `http://127.0.0.1:18474/debug/vars`, the dashboard on
`http://localhost:18473/v1/tenants/demo/dashboard/` (use `localhost`: the
browser keeps the session cookie only on a secure origin, and Safari needs
HTTPS).

`show` is the quickest look at the dashboard: it runs `up`, sends events
spread over the last 30 days (several repositories, both sources, every
rule; [`scripts/demo-seed.py`](../scripts/demo-seed.py)), copies a dashboard
token to the clipboard and opens the page: paste the token in the sign-in
form. Each run adds more events.

`up` and `hook-token` keep `export GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN=…` in
`~/.zshenv.secrets` (another file with `DEMO_SECRETS_FILE`). They are
idempotent: a token the collector still accepts is kept; otherwise, for
example after `reset`, a new one replaces that line. The other lines stay
as they are, a symlinked file is updated in place, and the file is left with
mode `600`. Point git-commit-sentinel at the demo:

```sh
source ~/.zshenv.secrets
git-commit-sentinel setup -telemetry-sink http \
  -telemetry-endpoint http://127.0.0.1:18473/v1/tenants/demo/events
```

`setup` copies the token into the git config; run it again after the token
is replaced.

The pod restarts its containers on failure; after a reboot of the host or
of the Podman machine run `up` again. Database passwords are random,
created once and kept in the Podman secret `collector-demo-credentials`.
SQL access: `podman exec -it collector-demo-postgres psql -U postgres -d collector`.

## Install

On a Linux server, as an unprivileged user with a systemd user service,
behind Apache (ADR 0014). Binaries: `collector-linux-amd64` and
`collector-admin-linux-amd64` from the
[releases](https://github.com/blue-noah/git-commit-sentinel-collector/releases),
checked against `SHA256SUMS`.

1. A DBA creates the database and runs [`deploy/roles.sql`](../deploy/roles.sql)
   with real passwords. It creates the roles `collector_migrate` (schema
   owner), `collector_ingest` (ingest) and `collector_reports` (dashboard),
   with their timeouts, and the schema `git_commit_sentinel_collector`, where
   every table lives. The service sets `search_path` on each connection: the
   DSNs need no `search_path`, and one they carry is replaced.
2. An administrator enables lingering for the service user:
   `loginctl enable-linger <user>`.
3. As the service user:

   ```sh
   mkdir -p ~/collector/bin ~/collector/keys ~/.config/systemd/user
   chmod 700 ~/collector/keys
   # copy collector and collector-admin into ~/collector/bin
   cp deploy/collector.env.example ~/collector/collector.env && chmod 600 ~/collector/collector.env
   # edit collector.env (see Configuration)
   cp deploy/collector.service ~/.config/systemd/user/
   set -a; . ~/collector/collector.env; set +a
   ~/collector/bin/collector migrate
   ~/collector/bin/collector-admin keys init
   ```

4. **Back up `~/collector/keys` now**, outside the database backups. Losing
   a pseudonym key makes its pseudonyms unrecoverable; losing a signing key
   means reissuing every token.
5. Start: `systemctl --user enable --now collector`, then
   `curl -s 127.0.0.1:18474/readyz`.
6. Publish it through Apache or nginx: see [Reverse proxy](#reverse-proxy).
   Clients then reach
   `https://<host>/git-commit-sentinel-collector/v1/tenants/<tenant>/events`.

More instances: run the same binaries with the same `collector.env` and a
copy of the keys directory; only the first instance generates keys. Use
PgBouncer in transaction mode for the ingest connections.

## Reverse proxy

Apache httpd 2.4 or nginx terminates TLS and forwards to the collector,
without the `/git-commit-sentinel-collector` prefix (ADR 0014, ADR 0026).
Each file has two sections:

1. **Ingest service**, the URL to give to the senders:
   `https://<host>/git-commit-sentinel-collector/v1/tenants/<tenant>/events`.
2. **Dashboard**, with its live stream, for the readers:
   `https://<host>/git-commit-sentinel-collector/v1/tenants/<tenant>/dashboard/`.
   Remove the section to publish the ingest service only.

Nothing else under the prefix reaches the collector. Each comes with a file to include, also attached to
every release:

| Server | File |
|---|---|
| Apache | [`git-commit-sentinel-collector-apache.inc`](../deploy/proxy/git-commit-sentinel-collector-apache.inc) |
| nginx | [`git-commit-sentinel-collector-nginx.inc`](../deploy/proxy/git-commit-sentinel-collector-nginx.inc) |

Whoever maintains the web server includes the file **inside the HTTPS
virtual host** (`<VirtualHost *:443>`, or the nginx `server` block with
`listen 443 ssl`), never at server level: there it would also publish the
service over plain HTTP. The `.inc` suffix keeps the file out of the
`conf.d/*.conf` that RHEL loads by itself. Apache needs `mod_proxy` and
`mod_proxy_http`; `mod_rewrite` is optional and enforces the 4 MiB body
limit on the ingest URL (without it, Apache sends any body on to the
collector). With either server, the limit applies only to bodies that
declare a `Content-Length`: chunked uploads without one reach the
collector, which reads 2 MiB and discards at most 8 MiB more. The files
point at `127.0.0.1:18473`: change it if `COLLECTOR_LISTEN_ADDR` differs.

Choose one of the two ways:

- **Copy the file** into the server's configuration, then include it:

  ```sh
  cp git-commit-sentinel-collector-apache.inc /etc/httpd/conf.d/
  # in the HTTPS <VirtualHost>:  Include conf.d/git-commit-sentinel-collector-apache.inc

  cp git-commit-sentinel-collector-nginx.inc /etc/nginx/conf.d/
  # in the HTTPS server block:   include conf.d/git-commit-sentinel-collector-nginx.inc;
  ```

  The copy is the web server maintainer's: each upgrade says whether it
  changed (see [Upgrade](#upgrade)).

- **Include it from its own directory**, kept apart from the server's
  configuration:

  ```sh
  install -d -o root -g root -m 0755 /opt/git-commit-sentinel-collector/proxy
  install -o root -g root -m 0644 git-commit-sentinel-collector-*.inc /opt/git-commit-sentinel-collector/proxy/
  # Apache:  Include /opt/git-commit-sentinel-collector/proxy/git-commit-sentinel-collector-apache.inc
  # nginx:   include /opt/git-commit-sentinel-collector/proxy/git-commit-sentinel-collector-nginx.inc;
  ```

  An upgrade replaces the files in the directory. The directory and its
  files belong to root: whoever can write a file the web server includes
  controls the web server, so never include it from the service user's
  home. With SELinux enforcing, if the web server cannot read the file
  (`ausearch -m avc -ts recent`), label the directory:
  `semanage fcontext -a -t httpd_config_t '/opt/git-commit-sentinel-collector/proxy(/.*)?'`
  then `restorecon -R /opt/git-commit-sentinel-collector/proxy`.

Either way, check and reload: `apachectl configtest && systemctl reload httpd`,
or `nginx -t && systemctl reload nginx`. Keep the `Authorization` header out
of the access log format (the default formats of both leave it out).

## Upgrade

1. Copy the new binaries into `~/collector/bin`.
2. `collector migrate`: the server refuses to start with pending migrations.
3. `systemctl --user restart collector`. Shutdown is graceful: requests in
   flight get up to 20 s.
4. Check `127.0.0.1:18474/readyz`, and `/livez` for the version.
5. If the release notes say the proxy files changed, update them as in
   [Reverse proxy](#reverse-proxy) and reload the web server.

## Configuration

Environment variables only, in `~/collector/collector.env` (mode `0600`).
Every problem is reported at startup, all at once, naming the variable;
the DSN is never printed.

| Variable | Default | |
|---|---|---|
| `COLLECTOR_DB_DSN` | required | `postgres://` URL of the `collector_ingest` role. Or `COLLECTOR_DB_DSN_FILE` with a path to a file holding it. |
| `COLLECTOR_DB_REPORTS_DSN` | required | `postgres://` URL of the `collector_reports` role, for the dashboard. Also `_FILE`. |
| `COLLECTOR_DB_MIGRATE_DSN` | required by `migrate` | `postgres://` URL of the `collector_migrate` role. Also `_FILE`. |
| `COLLECTOR_KEYS_DIR` | required | Directory of the signing and pseudonym keys. |
| `COLLECTOR_JWT_ISSUER` | required | `iss` of the tokens it issues and accepts. |
| `COLLECTOR_JWT_AUDIENCE` | required | `aud` of the tokens it issues and accepts. |
| `COLLECTOR_LISTEN_ADDR` | `127.0.0.1:18473` | Public API, behind Apache. |
| `COLLECTOR_INTERNAL_ADDR` | `127.0.0.1:18474` | `/livez`, `/readyz`, `/debug/vars`. Never expose it. |
| `COLLECTOR_DB_MAX_CONNS` | `10` | Ingest connection pool size. |
| `COLLECTOR_DB_REPORTS_MAX_CONNS` | `5` | Dashboard connection pool size. |
| `COLLECTOR_RATE_LIMIT` | `100/s,500` | Per token: requests per second, burst. |
| `COLLECTOR_TS_FUTURE_TOLERANCE` | `5m` | Events dated further in the future are rejected. |
| `COLLECTOR_TS_MAX_AGE` | `2160h` (90 days) | Older events are rejected. |
| `COLLECTOR_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `COLLECTOR_ADMIN_ACTOR` | `user@host` | `collector-admin` only: who is recorded in the audit. |

Use `sslmode=verify-full` and `connect_timeout=3` in the DSNs, as in
[`collector.env.example`](../deploy/collector.env.example).

## Tenants and tokens

A tenant is an organizational unit (a division, a company); its slug is in
the URL. Its identity mode decides what is stored for the author's email:
`hmac` (default, a keyed hash), `clear` or `none`.

```sh
collector-admin tenant add --slug division-a --name "Division A"     # --identity-mode hmac|clear|none
collector-admin tenant list
collector-admin token issue --tenant division-a --source git-commit-sentinel --note "workstations"
collector-admin token issue --tenant division-a --source scriptrunner-commit-check --note "bitbucket"
collector-admin token list
collector-admin token revoke --jti <jti>                              # effective within seconds
```

- The token is printed on stdout **only once**; details go to stderr.
- `--source` must match the `tool.name` of the events sent with that token.
- `--valid-days` defaults to 365. `--scope` defaults to `events:write`, the
  scope for sending events.
- Policy changes apply to new events only; stored events are never
  recomputed.

## Connect git-commit-sentinel

On every workstation, or through your configuration management, with a
token issued with `--source git-commit-sentinel`:

```sh
GIT_COMMIT_SENTINEL_TELEMETRY_TOKEN=<token> git-commit-sentinel setup \
  -telemetry-sink http \
  -telemetry-endpoint https://<host>/git-commit-sentinel-collector/v1/tenants/<tenant>/events
```

`git-commit-sentinel doctor` on the workstation shows the last delivery
with its `trace_id`, which is also in the collector's log line for that
request. Details: the
[git-commit-sentinel manual](https://github.com/blue-noah/git-commit-sentinel/blob/main/docs/MANUAL.md#usage-telemetry).

## Ingest API

For other producers (for example a server-side commit check).

```
POST /v1/tenants/{tenant}/events
Authorization: Bearer <token>
Content-Type: application/json
traceparent: 00-<trace-id>-<span-id>-01      (optional, W3C Trace Context)
```

Behind Apache the path starts with `/git-commit-sentinel-collector`.

**Body**: a JSON array of events, at most 2 MiB, each valid against
[`schema/`](../schema), the producer's JSON Schema. Each event has a
unique `id` (UUID): resending it is harmless, a duplicate is counted and
skipped. `tool.name` must equal the token's source.

**Responses**:

| Status | Meaning | Retry? |
|---|---|---|
| `202` | Batch stored. Body: `{"accepted": n, "duplicates": n, "rejected": n}`. Invalid events are counted in `rejected` and kept for inspection; they never fail the batch. | No |
| `401` | Token missing, malformed, expired, revoked or signed by an unknown key. | No, fix the token |
| `403` | Valid token for another tenant, or without the `events:write` scope. | No |
| `404` | Tenant slug not valid. | No |
| `429` | Over the token's rate limit. `Retry-After: 1`. | Yes |
| `503` | Server busy or database unavailable. `Retry-After: 1` when busy. | Yes, with backoff |
| `500` | Unexpected error. | Yes |

Errors have the body `{"error": "<code>", "trace_id": "<id>"}`; every
response carries `X-Request-Id` with the same trace id. The id is taken
from `traceparent` when present, so it matches the client's.

**Rejected events** are counted in the response and stored with a reason,
for the operator:

| Reason | Cause |
|---|---|
| `body_too_large` | Body over 2 MiB. |
| `undecodable_body` | Body is not a JSON array. |
| `invalid_event` | The event does not match the schema. |
| `source_mismatch` | `tool.name` differs from the token's source. |
| `ts_out_of_window` | `ts` more than 5 minutes in the future or older than 90 days (configurable). |

Clients should time out after 10 s; the server finishes within 8 s of
receiving the body.

## Dashboard

A page per tenant with what git-commit-sentinel finds: commits by outcome,
findings by rule and level, the most affected repositories over the last 7
or 30 days, and the latest commits, updated live. Personal and local
repositories are counted as two groups; no author identity is ever shown.

1. Issue a reading token: `collector-admin token issue --tenant division-a --scope reports:read --note "dashboard"`.
2. Open `https://<host>/git-commit-sentinel-collector/v1/tenants/division-a/dashboard/`
   and paste the token.

The token is kept in an `HttpOnly` cookie for 8 hours (less if it expires
earlier) and checked on every request: revoking it signs the reader out.
Each tenant has its own cookie. Scripts can call the same routes with
`Authorization: Bearer <token>`:

```sh
curl -H "Authorization: Bearer $TOKEN" \
  "https://<host>/git-commit-sentinel-collector/v1/tenants/division-a/dashboard/summary?days=30"
```

`summary` takes `days` (`7` or `30`) and `source` (a `tool.name`);
`stream` is a Server-Sent Events stream with one `commit` event per stored
event, and `resync` when updates may have been missed. Live updates come
from PostgreSQL `LISTEN/NOTIFY`, so they work with several instances. The
reverse proxy must not buffer the stream: the files in
[Reverse proxy](#reverse-proxy) take care of it.

## Personal data

Export or delete everything stored about one person:

```sh
collector-admin person export --email someone@example.com --reason "DSR-123" > export.jsonl
collector-admin person delete --email someone@example.com --yes --reason "DSR-123"
```

Both search the clear email and its HMAC under every usable pseudonym key.
The email itself is never stored nor logged. `--reason` (for example the
ticket of the request) goes into the audit.

## Audit

Every `collector-admin` command that changes something, or reads a person's
data, is recorded in the `admin_audit` table (ADR 0024): when, who, the
command, `ok` or `failed`, and identifiers such as tenant, jti, kid and
counts. Never an email address nor a token. The `collector_ingest` role can
add rows, not change or delete them.

```sh
collector-admin audit list             # last 30 days
collector-admin audit list --days 365
```

Who: `COLLECTOR_ADMIN_ACTOR` if set (useful with `podman exec`, where the OS
user is the service user), otherwise `user@host`. If an action succeeds but
its audit row cannot be written, the command prints its result and exits
with an error saying the entry is missing.

## Keys

Two kinds, one file per key in `COLLECTOR_KEYS_DIR`, mode `0400`:

- **Signing** keys sign the tokens (Ed25519).
- **Pseudonym** keys compute the HMAC of emails.

`collector-admin keys init` creates both on first installation; the
server also creates them at first start if missing. Each key's fingerprint
is registered in the database: the server refuses to start if a file is
missing or differs.

Rotation:

- Signing: `collector-admin keys rotate --kind signing`, reissue the
  tokens, then revoke the old ones. Tokens of the retired key keep working
  until revoked or expired.
- Pseudonym: `collector-admin keys rotate --kind pseudonym`, copy the new
  file to every instance, restart them. Old events keep the scheme of the
  key they were written with (`hmac-sha256/<kid>`).
- Back up the keys directory after every rotation.

## Retention

Runs every hour in the server, one instance at a time: events are kept 12
months (on `ts`), rejected events 90 days (on reception). On demand:
`collector-admin retention run`.

## Monitoring

On the internal port only:

- `GET /livez`: process alive, with its version.
- `GET /readyz`: `200` when the database answers and the circuit breaker
  is closed; otherwise `503` with the failed checks.
- `GET /debug/vars`: counters as JSON.

| Metric | |
|---|---|
| `collector_events_accepted`, `_duplicate`, `_rejected`, `_mismatched` | Events since start. |
| `collector_responses` | Responses by status code. |
| `collector_latency_ms` | Histogram: `le_10` … `le_5000`, `inf`, in ms. |
| `collector_requests_in_flight` | Requests being served, without dashboard streams. |
| `collector_dashboard_streams` | Open dashboard streams (at most 100 per instance). |
| `collector_breaker_state` | `closed`, `open`, `half-open`. Open: answers `503` without touching the database. |
| `collector_retention` | Last retention run. |

Counters restart at zero with the process; sum them across instances.

Logs are JSON lines in the user journal: `journalctl --user -u collector`.
One line per request with `trace_id`, tenant, source, status, duration and
counts; `warn` for 4xx and rejected events, `error` for 5xx. Find a client's
request: `journalctl --user -u collector | grep <trace_id>`.

State changes have their own lines:

| Message | Level | Meaning |
|---|---|---|
| `database unreachable: circuit opened, calls fail fast` | `warn` | The breaker of a pool (`pool`: `ingest`, `reports`) opened. |
| `database reachable again: circuit closed` | `info` | A probe passed. |
| `notification listener disconnected` / `reconnected` | `warn` / `info` | The `LISTEN` connection (`listener`: `collector_tokens`, `collector_events`) dropped and came back. |
| `token registry refresh failed` | `error` | The previous tokens stay in use; `/readyz` fails if it lasts. |
| `dashboard live update failed` | `warn` | Commits could not be read; open streams are told to resync. |
| `slow dashboard streams dropped` | `warn` | A browser fell behind; it reconnects by itself. |

With `COLLECTOR_LOG_LEVEL=debug` the collector also logs the breaker
probes, the listener connection attempts, every token registry reload
(trigger, keys, tokens) and every live update (commits, streams).

## Troubleshooting

| Symptom | Fix |
|---|---|
| The server does not start: `COLLECTOR_...: required` or `must be ...` | Fix the named variables in `collector.env`; all problems are listed at once. |
| The server does not start: pending migrations | Run `collector migrate` with `COLLECTOR_DB_MIGRATE_DSN` set. |
| The server does not start: key fingerprint mismatch or missing key file | The keys directory does not match the database. Restore it from the backup; never generate new keys over registered ones. |
| `/readyz` reports `database` | PostgreSQL unreachable or refusing the `collector_ingest` role: check the DSN, the network and `pg_hba.conf`. |
| `/readyz` reports `breaker` | Five connection errors in a row opened the breaker; it probes again after a few seconds. Fix the database first. |
| Clients get `401` | Token expired, revoked, from another environment (issuer/audience) or copied incompletely. Issue a new one. |
| Clients get `403` | The token is for another tenant (check the slug in the URL) or has the wrong scope. |
| `202` but `rejected` > 0 | Look up the request by `trace_id` in the log: it counts rejections by reason (`rejected_<reason>`). `ts_out_of_window` usually means a wrong clock on the client. `source_mismatch`: the token was issued with another `--source`. |
| Many `429` | One token sends more than `COLLECTOR_RATE_LIMIT`: raise it, or give each sending system its own token. |
| Many `503` with the database healthy | More concurrent requests than the pool allows: raise `COLLECTOR_DB_MAX_CONNS` (and the role's connection limit) or add an instance. |
| Apache or nginx answers `413` | Expected above 4 MiB on the ingest URL: the batch is too large for the proxy (with Apache, section 3 of its file). From 2 MiB to 4 MiB the collector answers `202` with the batch in `rejected`. A `413` below 4 MiB means the file was changed: include it unchanged, see [Reverse proxy](#reverse-proxy). |
| Dashboard: the sign-in succeeds but the page asks again | The browser refused the `Secure` cookie: open the page over HTTPS, or on `localhost` (not `127.0.0.1`) for the demo. |
| Dashboard: no live updates | The proxy buffers the stream (the files of [Reverse proxy](#reverse-proxy) prevent it), or the instance lost its `LISTEN` connection (warning "notification listener disconnected" in the log; it reconnects by itself). |
| Apache or nginx answers `502`/`504` | The collector is down or slow: `systemctl --user status collector`, `/readyz`. |

## Tests

- `go test ./...`: everything that needs no database.
- `scripts/test-postgres.sh`: also the PostgreSQL adapter, against a
  throwaway Podman container (`COLLECTOR_TEST_PG_IMAGE=postgres:15-alpine`
  for another version). CI runs it on PostgreSQL 15, 17 and 19.
- `scripts/test-e2e.py`: the real binaries end to end, against a throwaway
  Podman container, also through Apache and nginx with the files of
  [Reverse proxy](#reverse-proxy).
- Load tests: [`loadtest/`](../loadtest).
- Dashboard page ([`web/dashboard`](../web/dashboard), no build step): `go run
  ./web/devserver` serves it with in-memory data and live commits on
  `http://localhost:18480/v1/tenants/demo/dashboard/` (token `demo`).
  `pnpm install`, then `pnpm run lint`, `pnpm run format:check` and
  `pnpm run smoke` (Playwright; once: `pnpm exec playwright install chromium`).
