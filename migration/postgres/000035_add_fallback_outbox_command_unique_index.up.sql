-- Existing installations may have the outbox table without the primary-key
-- constraint from the original CREATE TABLE.  EnqueueFallback relies on
-- ON CONFLICT (command_id), so restore that uniqueness explicitly.
CREATE UNIQUE INDEX IF NOT EXISTS migration_fallback_outbox_command_id_uidx
    ON migration_fallback_outbox (command_id);
