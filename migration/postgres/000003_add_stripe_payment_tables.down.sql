ALTER TABLE IF EXISTS orders
    DROP CONSTRAINT IF EXISTS orders_payment_intent_id_fkey,
    DROP COLUMN IF EXISTS payment_intent_id;

ALTER TABLE IF EXISTS payment_releases
    DROP CONSTRAINT IF EXISTS payment_releases_seller_user_id_fkey,
    DROP CONSTRAINT IF EXISTS payment_releases_payment_intent_id_fkey,
    DROP CONSTRAINT IF EXISTS payment_releases_order_id_fkey;

ALTER TABLE IF EXISTS connect_accounts
    DROP CONSTRAINT IF EXISTS connect_accounts_user_id_fkey;

ALTER TABLE IF EXISTS payment_webhook_events
    DROP CONSTRAINT IF EXISTS payment_webhook_events_payment_intent_id_fkey;

ALTER TABLE IF EXISTS payment_intents
    DROP CONSTRAINT IF EXISTS payment_intents_order_id_fkey;

DROP INDEX IF EXISTS idx_payment_releases_seller_user_id;
DROP INDEX IF EXISTS idx_payment_releases_payment_intent_id;
DROP INDEX IF EXISTS idx_connect_accounts_stripe_account_id;
DROP INDEX IF EXISTS idx_payment_webhook_events_order_id;
DROP INDEX IF EXISTS idx_payment_intents_provider_intent_id;
DROP INDEX IF EXISTS idx_payment_intents_status;

DROP TABLE IF EXISTS payment_releases;
DROP TABLE IF EXISTS connect_accounts;
DROP TABLE IF EXISTS payment_webhook_events;
DROP TABLE IF EXISTS payment_intents;
