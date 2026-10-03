-- Kafka topics are consumed independently. Auth child events can legitimately
-- arrive before the credential/profile event, so projection tables must not
-- turn a valid event-order variation into an endless retry/drop loop.
ALTER TABLE IF EXISTS email_verification_codes
    DROP CONSTRAINT IF EXISTS email_verification_codes_user_id_fkey;
ALTER TABLE IF EXISTS refresh_tokens
    DROP CONSTRAINT IF EXISTS refresh_tokens_user_id_fkey;
ALTER TABLE IF EXISTS auth_user_roles
    DROP CONSTRAINT IF EXISTS auth_user_roles_user_id_fkey;
