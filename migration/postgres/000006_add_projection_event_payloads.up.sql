CREATE TABLE IF NOT EXISTS migration_event_payloads (
    event_id TEXT PRIMARY KEY,
    event_type TEXT NOT NULL,
    source_service TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    aggregate_version BIGINT NOT NULL DEFAULT 0,
    payload JSONB NOT NULL,
    occurred_at TIMESTAMPTZ NOT NULL,
    received_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS migration_event_payloads_aggregate_idx
    ON migration_event_payloads (aggregate_type, aggregate_id, aggregate_version);
