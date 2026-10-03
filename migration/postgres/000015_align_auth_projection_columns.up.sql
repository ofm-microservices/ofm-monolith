-- The auth projection migration was already applied by existing monolith
-- databases before username/status became part of the canonical auth event.
-- Keep this additive migration so upgraded runtimes receive the same shape as
-- clean-bootstrap databases.
ALTER TABLE IF EXISTS auth_credentials
    ADD COLUMN IF NOT EXISTS username text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'pending_registration';

CREATE INDEX IF NOT EXISTS idx_auth_credentials_username
    ON auth_credentials(username);

DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'auth_credentials')
       AND EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'email_verification_codes')
       AND NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'email_verification_codes_user_id_fkey') THEN
        ALTER TABLE email_verification_codes
            ADD CONSTRAINT email_verification_codes_user_id_fkey
            FOREIGN KEY (user_id) REFERENCES auth_credentials(user_id) ON DELETE CASCADE;
    END IF;
    IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'auth_credentials')
       AND EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'refresh_tokens')
       AND NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'refresh_tokens_user_id_fkey') THEN
        ALTER TABLE refresh_tokens
            ADD CONSTRAINT refresh_tokens_user_id_fkey
            FOREIGN KEY (user_id) REFERENCES auth_credentials(user_id) ON DELETE CASCADE;
    END IF;
    IF EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'auth_credentials')
       AND EXISTS (SELECT 1 FROM information_schema.tables WHERE table_name = 'auth_user_roles')
       AND NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'auth_user_roles_user_id_fkey') THEN
        ALTER TABLE auth_user_roles
            ADD CONSTRAINT auth_user_roles_user_id_fkey
            FOREIGN KEY (user_id) REFERENCES auth_credentials(user_id) ON DELETE CASCADE;
    END IF;
END $$;
