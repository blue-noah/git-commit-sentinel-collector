# 17. Logging, errors and tracing

## Status

Accepted

## Context

An error reported by a client must be found in the logs in one step. Logs must contain neither personal data nor secrets. The tracing format must be the standard one, so it does not change if an OpenTelemetry infrastructure arrives.

## Decision

### Tracing

- W3C Trace Context format (`traceparent`), without the OpenTelemetry SDK.
- A valid incoming `traceparent` is reused; otherwise a new `trace-id` is generated.
- The `trace-id` is returned to the client in the `X-Request-Id` header and in error bodies.

### Logging

- `slog` in JSON.
- One line per request, at the end of it: `trace_id`, `span_id`, `method`, `route` (pattern), `tenant`, `source`, `status`, `duration_ms`, `accepted`, `duplicates`, `rejected`.
- Levels:
  - `error`: a person must act (database unreachable, inconsistent key);
  - `warn`: client problems (rejected events, revoked token in use);
  - `info`: lifecycle (startup, configuration, generated keys, retention);
  - `debug`: off in production.
- Never logged: email, DSN, tokens, the `Authorization` header, raw payloads, key material. The pseudonym is allowed.

### Errors

- Typed domain errors in `entity` and `usecase`, matched with `errors.Is` / `errors.As`.
- Mapping to HTTP status codes only in `adapter/httpapi`, in a single table.
- Context added with `fmt.Errorf("…: %w", err)`.
- Error response body: `{"error":"<stable code>","trace_id":"…"}`. Internal details go to the log only.
- Panic recovery middleware: `500`, stack trace in the log.

## Consequences

- From an error's `trace_id` one gets to the matching log line.
- Log fields are already the OpenTelemetry ones.
- With git-commit-sentinel ADR 0006, the `trace_id` comes from the client and also shows up in its `doctor`.
