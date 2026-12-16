CREATE TABLE IF NOT EXISTS migration_realtime_outbox (
    event_id UUID PRIMARY KEY,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    event_type TEXT NOT NULL,
    operation TEXT NOT NULL DEFAULT 'created',
    schema_version INT NOT NULL DEFAULT 1,
    payload JSONB NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS migration_realtime_outbox_aggregate_idx
    ON migration_realtime_outbox (aggregate_id, occurred_at, event_id);
