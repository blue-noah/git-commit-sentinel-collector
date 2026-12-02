# 7. Time window and retention

## Status

Accepted

## Context

`ts` comes from the workstation clock, and events can stay queued offline for a long time. The data contains personal data: it must be kept only as long as needed.

## Decision

- An event with `ts` more than 5 minutes in the future or older than 90 days is rejected into `rejected_event`.
- Both `ts` and `received_at` (`Clock` port) are stored.
- Retention: `event` 12 months on `ts`; `rejected_event` 90 days on `received_at`. Automatic deletion in batches.
- Thresholds configurable service-wide, not per tenant.

## Consequences

- `received_at - ts` measures delivery delay.
- A badly wrong clock produces rejected events, visible in the dead-letter table.
