# 2. Minimal dependencies

## Status

Accepted

## Context

We want few dependencies to audit and no hand-written security code. We prefer the standard library and Go team modules; among third-party libraries, those with more than one maintainer. The Go 1.27 standard library covers routing with path parameters, `slog`, `uuid.NewV7()`, `encoding/json/v2`, `crypto/hmac`, `expvar`.

## Decision

Allowed direct dependencies:

- `github.com/go-jose/go-jose/v4`: JWT verification and signing. Several maintainers, no transitive dependencies. Imported only by `adapter/jwtauth` and the CLI signing adapter.
- `github.com/lib/pq`: the only Postgres driver, used through `database/sql`; `pq.Listener` for `LISTEN/NOTIFY`, only in the Postgres adapter. No transitive dependencies.
- `github.com/amacneil/dbmate/v2`: migrations (ADR 0011). Several maintainers, uses `lib/pq`.
- `golang.org/x/time/rate`: per-token rate limiting (ADR 0010). Go team module.

Payload validation lives in the entities, with `encoding/json/v2` (`RejectUnknownMembers`).

## Consequences

- Four direct dependencies and no transitive ones beyond them.
- `lib/pq` is effectively maintained by one person. The code depends on `database/sql`: changing driver touches one import and the listener adapter.
- Every new dependency requires a new ADR.
