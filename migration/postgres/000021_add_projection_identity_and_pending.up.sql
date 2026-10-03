-- UUID is the canonical identity of migrated entities.  This table is only
-- for legacy tables that still require a numeric key; UUID-backed projection
-- tables must continue to use their canonical UUID directly.
CREATE TABLE IF NOT EXISTS migration_id_mapping (
    entity_type TEXT NOT NULL,
    uuid_id UUID NOT NULL,
    legacy_id BIGINT GENERATED ALWAYS AS IDENTITY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (entity_type, uuid_id),
    UNIQUE (entity_type, legacy_id)
);

CREATE TABLE IF NOT EXISTS migration_pending_projections (
    event_id TEXT PRIMARY KEY,
    event_type TEXT NOT NULL,
    operation TEXT NOT NULL DEFAULT '',
    schema_version INT NOT NULL DEFAULT 1,
    source_service TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL,
    aggregate_version BIGINT NOT NULL DEFAULT 0,
    payload JSONB NOT NULL,
    missing_dependency TEXT NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error TEXT NOT NULL DEFAULT '',
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS migration_pending_projections_due_idx
    ON migration_pending_projections (next_attempt_at);

ALTER TABLE migration_pending_projections ADD COLUMN IF NOT EXISTS operation TEXT NOT NULL DEFAULT '';
ALTER TABLE migration_pending_projections ADD COLUMN IF NOT EXISTS schema_version INT NOT NULL DEFAULT 1;
ALTER TABLE migration_pending_projections ADD COLUMN IF NOT EXISTS occurred_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
