# 20. Load testing

## Status

Accepted

## Context

Pool size, rate limit and breaker thresholds (ADR 0010) must be confirmed with real measurements, locally and on the deployment machine.

## Decision

- Tool: Artillery.
- Locally: against the collector and the Postgres started with Podman (ADR 0012).
- On the deployment machine: Artillery runs from another machine against the public URL, through Apache and TLS.
- Dedicated `loadtest` tenant with several tokens: each has its own rate limit, several tokens measure the service capacity.
- Synthetic data: always-new `event_id`s, emails `loadtest-<n>@example.invalid`.
- Scenarios: steady load, spike, large batches, duplicate batches, slow or stopped database.
- Observed metrics: p95 and p99 latencies (`/debug/vars` and Artillery), `503`s, `429`s, breaker state.
- In production: off-hours, with notice to whoever runs the machine. Afterwards the `loadtest` tenant's data is deleted.

## Consequences

- Test data never mixes with the divisions' data.
- Nothing to install on the deployment server.
- ADR 0010 and ADR 0013 defaults are updated from the results.
