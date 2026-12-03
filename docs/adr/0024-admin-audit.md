# 24. Audit of administrative commands

## Status

Accepted

## Context

`collector-admin` creates tenants, issues and revokes tokens, rotates keys, and exports or erases a person's data (ADR 0008). Its output goes to the operator's terminal only, so afterwards nobody can tell who did what, or prove that an erasure request was carried out.

## Decision

- Every `collector-admin` command that changes something or reads a person's data appends one row to the `admin_audit` table: time, actor, command, outcome (`ok` or `failed`) and a JSON detail. `tenant list`, `token list` and `audit list` are not recorded.
- The actor is `COLLECTOR_ADMIN_ACTOR` when set, for example the operator behind `podman exec`, otherwise `user@host` of the process.
- The detail holds identifiers only: tenant, jti, kid, scope, counts, and the `--reason` of `person export` and `person delete` (for example the ticket of the request). Never an email address nor a token.
- The role `collector-admin` connects with can insert and read rows, not update or delete them.
- If the action succeeds but the row cannot be written, the command still prints its result and exits with an error that says so.
- `collector-admin audit list [--days 30]` prints the rows.

## Consequences

- The audit lives with the data, in the same database backups, and is kept without a time limit: a few rows per administrative action.
- Who reads it needs the database, not access to a workstation.
