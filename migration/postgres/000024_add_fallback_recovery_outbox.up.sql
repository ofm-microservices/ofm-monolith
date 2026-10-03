-- Durable hand-off for writes accepted by the monolith while a gRPC service is
-- unavailable. This is a command outbox, not a projection of service tables.
CREATE TABLE IF NOT EXISTS migration_fallback_operations (
    command_id TEXT PRIMARY KEY,
    correlation_id TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    aggregate_type TEXT NOT NULL,
    operation TEXT NOT NULL,
    legacy_id BIGINT,
    uuid_id UUID,
    status TEXT NOT NULL DEFAULT 'pending',
    payload JSONB NOT NULL,
    attempts INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (idempotency_key)
);

CREATE INDEX IF NOT EXISTS migration_fallback_operations_due_idx
    ON migration_fallback_operations (status, next_attempt_at);

CREATE TABLE IF NOT EXISTS migration_fallback_outbox (
    command_id TEXT PRIMARY KEY REFERENCES migration_fallback_operations(command_id),
    topic TEXT NOT NULL,
    key TEXT NOT NULL,
    envelope JSONB NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    attempts INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    published_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS migration_fallback_outbox_due_idx
    ON migration_fallback_outbox (status, next_attempt_at);

CREATE TABLE IF NOT EXISTS migration_fallback_consumed_commands (
    command_id TEXT PRIMARY KEY,
    aggregate_type TEXT NOT NULL,
    aggregate_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'completed',
    error TEXT NOT NULL DEFAULT '',
    consumed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
