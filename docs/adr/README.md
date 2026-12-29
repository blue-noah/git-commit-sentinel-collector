# Architecture Decision Records

One file per decision, in the Nygard format: Status, Context, Decision, Consequences. Never edited after acceptance: a changed decision is a new ADR that supersedes the old one.

| ADR | Decision |
|---|---|
| [0001](0001-clean-architecture.md) | Clean architecture in Go |
| [0002](0002-minimal-dependencies.md) | Minimal dependencies: `go-jose`, `lib/pq`, `dbmate`, `x/time/rate` |
| [0003](0003-idempotency.md) | Idempotency: client `event_id`, server `id` |
| [0004](0004-tenant-in-path.md) | Tenant in the path, verified against the JWT |
| [0005](0005-jwt.md) | JWTs issued by our CLI, `jti` allowlist, EdDSA |
| [0006](0006-error-semantics.md) | Content errors: `202` and a dead-letter table |
| [0007](0007-time-window-and-retention.md) | Event time window and retention |
| [0008](0008-identity-and-pseudonymization.md) | Identity: per-tenant policy, per-row provenance, HMAC keys |
| [0009](0009-copied-schema.md) | JSON Schema copied from the producer |
| [0010](0010-ingest-reliability-and-scalability.md) | Ingest reliability and scalability |
| [0011](0011-migrations.md) | Forward-only migrations with `dbmate` |
| [0012](0012-postgres-tests.md) | Postgres tests local only, skipped without `COLLECTOR_TEST_DSN` (superseded by 0027) |
| [0013](0013-configuration.md) | Configuration from environment variables |
| [0014](0014-deployment.md) | Deployment: single instance, user systemd, behind Apache |
| [0015](0015-dependency-updates-and-ci.md) | Dependabot and CI checks on every PR |
| [0016](0016-testing.md) | Testing: BDD style, coverage, mutation testing |
| [0017](0017-logging-errors-tracing.md) | Logging, errors and W3C Trace Context |
| [0018](0018-releases-and-versioning.md) | Semver releases from tags |
| [0019](0019-retention-job.md) | In-process retention job |
| [0020](0020-load-testing.md) | Load testing with Artillery |
| [0021](0021-findings-dashboard.md) | Findings dashboard with live updates over SSE |
| [0022](0022-dashboard-sign-in.md) | Dashboard sign-in: the token in a per-tenant cookie |
| [0023](0023-dashboard-frontend.md) | Dashboard frontend: web platform, no build |
| [0024](0024-admin-audit.md) | Audit of administrative commands |
| [0025](0025-dedicated-sql-schema.md) | A dedicated SQL schema |
| [0026](0026-reverse-proxy-includes.md) | Reverse proxy configuration as files to include |
| [0027](0027-postgres-tests-in-ci.md) | Postgres tests in CI on versions 15, 17 and the latest |
