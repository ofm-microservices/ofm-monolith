CREATE TABLE IF NOT EXISTS migration_projection_failures (
    id BIGSERIAL PRIMARY KEY,
    original_topic TEXT NOT NULL,
    original_partition INT NOT NULL,
    original_offset BIGINT NOT NULL,
    original_key BYTEA,
    original_value BYTEA NOT NULL,
    attempts INT NOT NULL,
    error_class TEXT NOT NULL,
    error_message TEXT NOT NULL,
    failed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at TIMESTAMPTZ,
    UNIQUE (original_topic, original_partition, original_offset)
);
