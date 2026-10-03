ALTER TABLE migration_recovery_order_context ADD COLUMN IF NOT EXISTS gig_id BIGINT;
ALTER TABLE migration_recovery_order_context ADD COLUMN IF NOT EXISTS package_id BIGINT;
