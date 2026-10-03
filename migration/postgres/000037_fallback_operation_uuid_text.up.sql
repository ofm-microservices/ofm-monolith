-- Older numeric-only deployments created uuid_id as BIGINT even though the
-- fallback operation contract stores the service-owned UUID. TEXT preserves
-- any historical numeric values while allowing new UUID mappings.
ALTER TABLE migration_fallback_operations
    ALTER COLUMN uuid_id TYPE TEXT USING uuid_id::text;
