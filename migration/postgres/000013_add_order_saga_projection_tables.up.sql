-- Explicit PostgreSQL projections for the order-saga Scylla rows. The
-- JSONB compatibility snapshot remains for older event shapes.
CREATE TABLE IF NOT EXISTS order_saga_sessions (
    saga_id text PRIMARY KEY,
    order_id text,
    buyer_id text,
    seller_id text,
    seller_username text,
    buyer_email text,
    realtime_connection_id text,
    gig_id text,
    gig_title text,
    picture_file_id text,
    package_id text,
    package_tier text,
    package_description text,
    package_delivery_days integer,
    price_cents bigint,
    currency text,
    status text,
    created_at timestamptz,
    updated_at timestamptz
);

CREATE INDEX IF NOT EXISTS idx_order_saga_sessions_order_id
    ON order_saga_sessions(order_id);

CREATE TABLE IF NOT EXISTS order_saga_steps (
    saga_id text NOT NULL,
    step_key text NOT NULL,
    status text,
    attempt integer,
    max_attempts integer,
    next_attempt_at timestamptz,
    locked_until timestamptz,
    last_error text,
    idempotency_key text,
    created_at timestamptz,
    updated_at timestamptz,
    PRIMARY KEY (saga_id, step_key)
);
