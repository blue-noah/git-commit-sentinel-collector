# 4. Tenant in the path, verified against the JWT

## Status

Accepted

## Context

Tenants are divisions of the same company. We want the tenant visible for routing and logging, but a value declared by the client cannot be trusted.

## Decision

- Endpoint: `POST /v1/tenants/{tenant}/events`.
- `{tenant}` is a slug `^[a-z0-9-]{1,63}$`, validated before any use.
- The token is mandatory. The tenant in the path must match the JWT `tenant` claim (ADR 0005); the comparison lives in the use case.
- `401` for a missing or invalid token, `403` for a tenant mismatch.
- Logs record the tenant from the path and the outcome of the check.

## Consequences

- Per-tenant routing, logging and rate limiting without decoding the token.
- Two sources for the same information: a misconfiguration yields `403`, the client re-queues and delivers once it is fixed.
- The slug ends up in the workstations' git config.
