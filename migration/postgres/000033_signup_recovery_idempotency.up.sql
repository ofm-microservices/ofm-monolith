ALTER TABLE signup_sessions
    ADD COLUMN IF NOT EXISTS recovery_command_id TEXT NOT NULL DEFAULT '';

CREATE UNIQUE INDEX IF NOT EXISTS signup_sessions_recovery_command_id_uq
    ON signup_sessions (recovery_command_id)
    WHERE recovery_command_id <> '';
