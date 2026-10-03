-- The original fallback table may have been created before the idempotency
-- constraint was introduced.  The application uses ON CONFLICT
-- (idempotency_key), so keep the database contract explicit for existing
-- installations as well as fresh ones.
CREATE UNIQUE INDEX IF NOT EXISTS migration_fallback_operations_idempotency_key_uidx
    ON migration_fallback_operations (idempotency_key);
