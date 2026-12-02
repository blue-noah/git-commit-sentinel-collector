-- Run once by a DBA, as a superuser, in the collector database (ADR 0010, ADR 0014).
-- Replace the passwords; the migrations grant the table privileges.
CREATE ROLE collector_migrate LOGIN PASSWORD 'CHANGE_ME';
CREATE ROLE collector_ingest  LOGIN PASSWORD 'CHANGE_ME';
CREATE ROLE collector_reports LOGIN PASSWORD 'CHANGE_ME';

ALTER DATABASE collector OWNER TO collector_migrate;
ALTER SCHEMA public OWNER TO collector_migrate;
GRANT USAGE ON SCHEMA public TO collector_ingest, collector_reports;

-- Timeouts live on the roles, not only in the application (ADR 0010).
ALTER ROLE collector_ingest SET statement_timeout = '5s';
ALTER ROLE collector_ingest SET lock_timeout = '1s';
ALTER ROLE collector_ingest SET idle_in_transaction_session_timeout = '10s';
ALTER ROLE collector_reports SET statement_timeout = '30s';
ALTER ROLE collector_reports SET idle_in_transaction_session_timeout = '10s';
