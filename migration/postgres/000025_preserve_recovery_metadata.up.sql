ALTER TABLE migration_pending_projections ADD COLUMN IF NOT EXISTS command_id TEXT NOT NULL DEFAULT '';
ALTER TABLE migration_pending_projections ADD COLUMN IF NOT EXISTS correlation_id TEXT NOT NULL DEFAULT '';
ALTER TABLE migration_pending_projections ADD COLUMN IF NOT EXISTS causation_id TEXT NOT NULL DEFAULT '';
ALTER TABLE migration_pending_projections ADD COLUMN IF NOT EXISTS idempotency_key TEXT NOT NULL DEFAULT '';
