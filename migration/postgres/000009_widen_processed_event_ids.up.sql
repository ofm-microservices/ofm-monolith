-- CDC bridges use stable string event identifiers (not necessarily UUIDs).
ALTER TABLE IF EXISTS processed_events
    ALTER COLUMN event_id TYPE TEXT USING event_id::text,
    ALTER COLUMN aggregate_id TYPE TEXT USING aggregate_id::text;
ALTER TABLE IF EXISTS migration_event_payloads
    ALTER COLUMN event_id TYPE TEXT USING event_id::text,
    ALTER COLUMN aggregate_id TYPE TEXT USING aggregate_id::text;
