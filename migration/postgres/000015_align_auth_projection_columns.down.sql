ALTER TABLE IF EXISTS auth_user_roles DROP CONSTRAINT IF EXISTS auth_user_roles_user_id_fkey;
ALTER TABLE IF EXISTS refresh_tokens DROP CONSTRAINT IF EXISTS refresh_tokens_user_id_fkey;
ALTER TABLE IF EXISTS email_verification_codes DROP CONSTRAINT IF EXISTS email_verification_codes_user_id_fkey;
DROP INDEX IF EXISTS idx_auth_credentials_username;
ALTER TABLE IF EXISTS auth_credentials
    DROP COLUMN IF EXISTS username,
    DROP COLUMN IF EXISTS status;
