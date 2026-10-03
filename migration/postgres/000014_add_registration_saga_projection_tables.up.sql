-- Explicit PostgreSQL projections for registration-saga Scylla rows.
CREATE TABLE IF NOT EXISTS registration_saga_sessions (
    session_id text PRIMARY KEY,
    client_id text,
    user_id text,
    email text,
    username text,
    status text,
    created_at timestamptz,
    updated_at timestamptz
);

CREATE INDEX IF NOT EXISTS idx_registration_saga_sessions_email
    ON registration_saga_sessions(email);
CREATE INDEX IF NOT EXISTS idx_registration_saga_sessions_username
    ON registration_saga_sessions(username);

CREATE TABLE IF NOT EXISTS registration_saga_steps (
    session_id text NOT NULL,
    step_key text NOT NULL,
    status text,
    created_at timestamptz,
    updated_at timestamptz,
    PRIMARY KEY (session_id, step_key)
);
