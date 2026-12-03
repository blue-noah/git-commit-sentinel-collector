-- migrate:up

-- What collector-admin changed or read about people (ADR 0024). Append-only
-- for the role collector-admin connects with: it can add and read rows, not
-- change or delete them. Never holds an email address or a token.
CREATE TABLE admin_audit (
    id      uuid PRIMARY KEY,
    at      timestamptz NOT NULL,
    actor   text NOT NULL,
    command text NOT NULL,
    outcome text NOT NULL CHECK (outcome IN ('ok', 'failed')),
    detail  jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX admin_audit_at ON admin_audit (at);

GRANT SELECT, INSERT ON admin_audit TO collector_ingest;

-- migrate:down
