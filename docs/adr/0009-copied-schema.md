# 9. JSON Schema copied from the producer

## Status

Accepted

## Context

The event schema is defined in git-commit-sentinel (`docs/telemetry-event.schema.json`). A local copy is the simplest solution and does not tie the two repos together.

## Decision

- The schema is copied into this repo, with a README stating the source repo and commit.
- Changes are made in git-commit-sentinel first, then copied again.
- A test checks that entity validation matches the copied schema (properties, `required`, `enum`, `pattern`).

## Consequences

- No dependency on the producer's repo.
- The two copies can drift apart: when that happens, how to share the schema is reconsidered.
