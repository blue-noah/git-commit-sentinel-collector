# 8. Identity and pseudonymization

## Status

Accepted

## Context

We want to tell people apart to know where to act on errors. The author's email is personal data (GDPR), and per-person data may fall under art. 4 of the Italian Workers' Statute (Statuto dei Lavoratori). The pseudonym must be computed with a key that stays on the server.

## Decision

- The client sends `actor.email` (from `git var GIT_AUTHOR_IDENT`) and `actor.installation_id` (random UUIDv7 per installation: stable, unique, no names).
- Per-tenant policy: `tenant.identity_mode` = `none` | `hmac` | `clear`, default `hmac`.
- Per-row provenance: `event.actor_identity` (HMAC hex, email or `NULL`) and `event.actor_identity_scheme` (e.g. `hmac-sha256/k1`, `clear`, `none`).
- HMAC-SHA256 computed at ingest on the normalized email (trimmed, lowercase); one key for the whole service. The email is never stored (not even in `payload` or `raw`) nor logged.
- Keys: one file per `kid`, permissions `0400`, on a volume separate from the database and outside its backups.
- `pseudonym_key` registry: `kid`, SHA-256 fingerprint, `status` = `active` | `retired` | `destroyed`, transition timestamps. At most one `active` key.
- Startup:
  - empty registry and no file: generate `k1` (`O_EXCL`, Postgres advisory lock), register the fingerprint, log a backup warning;
  - file present and empty registry: register the fingerprint;
  - fingerprint mismatch, or missing file for an `active`/`retired` key: the service does not start.
- CLI: `collector-admin pseudonym-key init|rotate`; export and deletion of a person's data given their email address.
- Policy or key changes apply to new events only. The past is never recomputed.
- Pseudonymization happens in the application: key and email never reach the database.

## Consequences

- People are counted, not just installations.
- Whoever administers the machine holding the key can re-identify a person: art. 4 must be checked with a labour lawyer before production.
- Destroying a key makes its pseudonyms irreversible.
- Losing a key without a backup breaks pseudonym continuity.
