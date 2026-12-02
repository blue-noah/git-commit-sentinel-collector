-- migrate:up

-- Roles collector_ingest and collector_reports are created by a DBA (ADR 0014).

CREATE TABLE tenant (
    id            uuid PRIMARY KEY,
    slug          text NOT NULL UNIQUE CHECK (slug ~ '^[a-z0-9-]{1,63}$'),
    name          text NOT NULL,
    identity_mode text NOT NULL DEFAULT 'hmac' CHECK (identity_mode IN ('none', 'hmac', 'clear')),
    created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE signing_key (
    kid        text PRIMARY KEY,
    public_key bytea NOT NULL CHECK (length(public_key) = 32),
    status     text NOT NULL CHECK (status IN ('active', 'retired', 'revoked')),
    created_at timestamptz NOT NULL DEFAULT now(),
    retired_at timestamptz,
    revoked_at timestamptz
);
CREATE UNIQUE INDEX signing_key_one_active ON signing_key ((true)) WHERE status = 'active';

CREATE TABLE issued_token (
    jti        uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenant (id),
    kid        text NOT NULL REFERENCES signing_key (kid),
    source     text,
    scope      text NOT NULL CHECK (scope IN ('events:write', 'reports:read')),
    issued_at  timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    note       text NOT NULL DEFAULT '',
    revoked_at timestamptz
);

CREATE TABLE pseudonym_key (
    kid          text PRIMARY KEY,
    fingerprint  bytea NOT NULL CHECK (length(fingerprint) = 32),
    status       text NOT NULL CHECK (status IN ('active', 'retired', 'destroyed')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    retired_at   timestamptz,
    destroyed_at timestamptz
);
CREATE UNIQUE INDEX pseudonym_key_one_active ON pseudonym_key ((true)) WHERE status = 'active';

CREATE TABLE event (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenant (id),
    client_event_id       uuid NOT NULL,
    schema_version        smallint NOT NULL,
    ts                    timestamptz NOT NULL,
    received_at           timestamptz NOT NULL,
    actor_identity        text,
    actor_identity_scheme text NOT NULL,
    actor_installation_id uuid NOT NULL,
    repo_kind             text NOT NULL CHECK (repo_kind IN ('remote', 'personal', 'local')),
    repo_host             text,
    repo_path             text,
    outcome               text NOT NULL CHECK (outcome IN ('passed', 'warned', 'rejected')),
    tool_name             text NOT NULL,
    tool_version          text NOT NULL,
    git_version           text NOT NULL,
    os                    text NOT NULL,
    arch                  text NOT NULL,
    payload               jsonb NOT NULL,
    UNIQUE (tenant_id, client_event_id),
    CHECK ((repo_kind = 'remote') = (repo_host IS NOT NULL AND repo_path IS NOT NULL)),
    CHECK ((repo_host IS NULL) = (repo_path IS NULL))
);
CREATE INDEX event_tenant_ts ON event (tenant_id, ts);
CREATE INDEX event_ts ON event (ts);

CREATE TABLE finding (
    event_id uuid NOT NULL REFERENCES event (id) ON DELETE CASCADE,
    rule     text NOT NULL,
    level    text NOT NULL CHECK (level IN ('warn', 'error')),
    PRIMARY KEY (event_id, rule)
);

CREATE TABLE rejected_event (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenant (id),
    received_at timestamptz NOT NULL,
    reason      text NOT NULL,
    detail      text NOT NULL,
    raw         bytea,
    body_size   integer NOT NULL,
    body_sha256 bytea NOT NULL CHECK (length(body_sha256) = 32)
);
-- Personal data requests look events up by identity (ADR 0008).
CREATE INDEX event_actor_identity ON event (actor_identity, actor_identity_scheme) WHERE actor_identity IS NOT NULL;
CREATE INDEX rejected_event_received_at ON rejected_event (received_at);

GRANT SELECT, INSERT, UPDATE ON tenant, signing_key, issued_token, pseudonym_key TO collector_ingest;
GRANT SELECT, INSERT, DELETE ON event, finding, rejected_event TO collector_ingest;
GRANT SELECT ON tenant, signing_key, issued_token, event, finding TO collector_reports;
-- The server refuses to start with pending migrations (ADR 0011).
GRANT SELECT ON schema_migrations TO collector_ingest;

-- Revoked or issued tokens are announced so the server refreshes its allowlist (ADR 0010).
CREATE FUNCTION notify_token_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('collector_tokens', '');
    RETURN NULL;
END;
$$;
CREATE TRIGGER issued_token_changed AFTER INSERT OR UPDATE OR DELETE ON issued_token
    FOR EACH STATEMENT EXECUTE FUNCTION notify_token_change();
CREATE TRIGGER signing_key_changed AFTER INSERT OR UPDATE OR DELETE ON signing_key
    FOR EACH STATEMENT EXECUTE FUNCTION notify_token_change();

-- migrate:down
