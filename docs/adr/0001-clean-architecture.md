# 1. Clean architecture in Go

## Status

Accepted

## Context

The collector receives git-commit-sentinel telemetry events (ADR 0005 in that repo) and stores them. Domain rules (validation, idempotency, identity) must be testable without a database, HTTP or external libraries.

## Decision

- Language: Go.
- Layers, with dependencies pointing inward only:
  - `internal/entity`: `Event`, `Finding` and value objects; validation in constructors; standard library only.
  - `internal/usecase`: `IngestEvents`, `IssueToken`, `RevokeToken`; defines the ports (`TokenVerifier`, `TokenRegistry`, `EventStore`, `Pseudonymizer`, `IDGenerator`, `Clock`).
  - `internal/adapter`: `httpapi`, `jwtauth`, `postgres`, implementations of the ports.
  - `cmd/collector` (server) and `cmd/collector-admin` (CLI): composition roots.
- Interfaces are defined by their consumer, not by their implementer.

## Consequences

- Use cases are tested with in-memory fakes; only `adapter/postgres` needs a real database.
- Each external library is confined to a single package (see ADR 0002).
- Server and CLI share use cases and adapters.
