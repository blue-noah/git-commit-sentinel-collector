# 6. Error semantics

## Status

Accepted

## Context

For the client, any non-2xx response re-queues the whole batch. Answering a content error with a non-2xx would make the same batch retry forever, until the queue fills up.

## Decision

- Content errors (invalid event, undecodable body, body over 2 MiB): `202`; valid events are stored, the others go to `rejected_event`.
- Non-2xx only when a new attempt can succeed: `401`/`403` (authentication), `5xx` (server, database).
- `rejected_event` is written only after authentication. It holds reason, size, SHA-256 of the body and `raw` when readable (with the email already transformed, ADR 0008); `raw` is `NULL` when the body is unreadable.
- One transaction per batch; on error, rollback and `5xx`.
- Response body: `{"accepted": n, "duplicates": n, "rejected": n}`, for debugging only.

## Consequences

- No batch is stuck in a queue because of a content error.
- Client errors remain analyzable on the server.
- Unauthenticated callers cannot fill the dead-letter table.
