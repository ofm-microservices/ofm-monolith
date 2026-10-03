-- Numeric cutover preserves the service-owned natural keys as unique
-- projection identities so ON CONFLICT upserts remain valid.
CREATE UNIQUE INDEX IF NOT EXISTS order_saga_sessions_saga_id_uq
    ON order_saga_sessions (saga_id);
CREATE UNIQUE INDEX IF NOT EXISTS order_saga_steps_saga_step_uq
    ON order_saga_steps (saga_id, step_key);
CREATE UNIQUE INDEX IF NOT EXISTS registration_saga_sessions_session_id_uq
    ON registration_saga_sessions (session_id);
CREATE UNIQUE INDEX IF NOT EXISTS registration_saga_steps_session_step_uq
    ON registration_saga_steps (session_id, step_key);
