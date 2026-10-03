CREATE TABLE IF NOT EXISTS registration_saga_projection (
    registration_id UUID PRIMARY KEY,
    status TEXT NOT NULL,
    payload JSONB NOT NULL,
    aggregate_version BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS order_saga_projection (
    order_id UUID PRIMARY KEY,
    status TEXT NOT NULL,
    payload JSONB NOT NULL,
    aggregate_version BIGINT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
