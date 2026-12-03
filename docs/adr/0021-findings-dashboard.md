# 21. Findings dashboard

## Status

Accepted

## Context

A division wants to see, without SQL, what git-commit-sentinel finds in its commits: which rules fire, where, and what is arriving now. A minimal page is enough; it must update live and must not slow down ingest.

## Decision

### Routes

Per tenant, on the public listener, next to ingest (ADR 0004):

| Route | |
|---|---|
| `GET /v1/tenants/{tenant}/dashboard/` | The page, static. |
| `GET /v1/tenants/{tenant}/dashboard/assets/…` | Its scripts and styles. |
| `POST /v1/tenants/{tenant}/dashboard/login`, `…/logout` | Sign-in (ADR 0022). |
| `GET /v1/tenants/{tenant}/dashboard/summary?days=7\|30` | JSON: counts by outcome, findings by rule and level, the most affected repositories, the latest events. |
| `GET /v1/tenants/{tenant}/dashboard/stream` | Server-Sent Events: one `commit` event per stored event. |

- The token's tenant must match the path, as for ingest; the scope must be `reports:read`.
- Every figure is split by source (`tool.name`), as ADR 0005 requires; the page filters by one source.
- Personal and local repositories are counted as two groups, never by name.
- No identity is ever returned: not the pseudonym, not the installation id.

### Reads

- Separate pool and role, `collector_reports`, from `COLLECTOR_DB_REPORTS_DSN` (ADR 0013): reports never take connections from ingest (ADR 0010).
- Queries on `event (tenant_id, ts)`, request timeout 10 s, `statement_timeout` 30 s on the role.

### Live updates

- An `AFTER INSERT … FOR EACH STATEMENT` trigger on `event` sends the new ids with `pg_notify('collector_events', …)`, in chunks under the 8000-byte payload limit. Notifications are delivered on commit, so the ids are always readable.
- Each instance keeps one `LISTEN` connection (reports DSN), reads the notified events for the tenants it has subscribers for, and fans them out. Works with any number of instances.
- Stream:
  - `retry: 5000`; a comment every 15 s, below Apache's proxy timeout;
  - no replay: after a reconnection the page reloads the summary;
  - each subscriber has a bounded buffer; a subscriber that falls behind is disconnected, then reconnects;
  - at most 100 streams per instance, then `503`.
- The stream is excluded from the latency histogram and from `collector_requests_in_flight`; `collector_dashboard_streams` counts open streams.

## Consequences

- One more trigger on the ingest path: one statement and a few `pg_notify` per batch.
- `COLLECTOR_DB_REPORTS_DSN` becomes required, as already planned by ADR 0013.
- Apache must not buffer the stream: `flushpackets=on` on the dashboard location.
- Without the `LISTEN` connection the page still works, without live updates.
