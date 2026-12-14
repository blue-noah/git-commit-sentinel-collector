# 25. A dedicated SQL schema

## Status

Accepted

## Context

The tables, `schema_migrations` included, were created in `public`. The database may be shared with other applications, and `public` belongs to nobody in particular: its contents and grants are not the project's.

## Decision

- Every table lives in the schema `git_commit_sentinel_collector`: the project name, with underscores so it never needs quoting.
- The DBA creates the schema, owned by `collector_migrate`, and grants `USAGE` on it to `collector_ingest` and `collector_reports` (`deploy/roles.sql`).
- The service sets `search_path` to the schema on every connection, replacing any `search_path` in the DSN. Migrations and queries stay unqualified.
- dbmate keeps `schema_migrations` in the same schema, named explicitly.

## Consequences

- The collector touches nothing outside its schema; the DSNs do not change.
- A database created by an earlier version keeps its tables in `public`: it is recreated, not migrated.
