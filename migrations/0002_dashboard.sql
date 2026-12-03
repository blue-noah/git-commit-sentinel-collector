-- migrate:up

-- New events are announced so the dashboard streams them (ADR 0021). Ids
-- are sent in chunks of 200, under the 8000-byte payload limit; notifications
-- are delivered on commit, when the rows are readable.
CREATE FUNCTION notify_event_insert() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    chunk text;
BEGIN
    FOR chunk IN
        SELECT string_agg(id::text, ',')
        FROM (SELECT id, (row_number() OVER () - 1) / 200 AS n FROM inserted) numbered
        GROUP BY n
    LOOP
        PERFORM pg_notify('collector_events', chunk);
    END LOOP;
    RETURN NULL;
END;
$$;
CREATE TRIGGER event_inserted AFTER INSERT ON event
    REFERENCING NEW TABLE AS inserted
    FOR EACH STATEMENT EXECUTE FUNCTION notify_event_insert();

-- migrate:down
