-- Minimal dependency context used by monolith fallback writes. This is not a
-- public order projection; it only validates order participants during chat fallback.
CREATE TABLE IF NOT EXISTS migration_recovery_order_context (
    order_id BIGINT PRIMARY KEY,
    buyer_id BIGINT NOT NULL,
    seller_user_id BIGINT NOT NULL,
    gig_id BIGINT,
    package_id BIGINT,
    status TEXT NOT NULL DEFAULT 'open',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
ALTER TABLE migration_recovery_order_context ADD COLUMN IF NOT EXISTS gig_id BIGINT;
ALTER TABLE migration_recovery_order_context ADD COLUMN IF NOT EXISTS package_id BIGINT;
CREATE INDEX IF NOT EXISTS idx_migration_recovery_order_context_buyer
    ON migration_recovery_order_context (buyer_id);
