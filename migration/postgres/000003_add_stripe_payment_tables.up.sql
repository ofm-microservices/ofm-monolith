ALTER TABLE IF EXISTS orders
    ADD COLUMN IF NOT EXISTS payment_intent_id uuid;

CREATE TABLE IF NOT EXISTS payment_intents (
    payment_intent_id uuid PRIMARY KEY,
    order_id uuid NOT NULL UNIQUE,
    provider text NOT NULL,
    provider_intent_id text,
    checkout_url text,
    amount_cents bigint NOT NULL,
    currency text NOT NULL,
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS payment_webhook_events (
    event_id text PRIMARY KEY,
    provider text NOT NULL,
    order_id uuid,
    payment_intent_id uuid,
    status text NOT NULL,
    payload_json text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS connect_accounts (
    user_id uuid PRIMARY KEY,
    stripe_account_id text NOT NULL UNIQUE,
    status text NOT NULL,
    details_submitted boolean NOT NULL DEFAULT false,
    charges_enabled boolean NOT NULL DEFAULT false,
    payouts_enabled boolean NOT NULL DEFAULT false,
    disabled_reason text,
    onboarding_url text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS payment_releases (
    payment_release_id uuid PRIMARY KEY,
    order_id uuid NOT NULL UNIQUE,
    payment_intent_id uuid NOT NULL,
    seller_user_id uuid NOT NULL,
    amount_cents bigint NOT NULL,
    currency text NOT NULL,
    freelancer_percentage int4 NOT NULL DEFAULT 0,
    customer_percentage int4 NOT NULL DEFAULT 0,
    freelancer_amount_cents bigint NOT NULL DEFAULT 0,
    customer_amount_cents bigint NOT NULL DEFAULT 0,
    idempotency_key text NOT NULL,
    stripe_transfer_id text,
    stripe_refund_id text,
    status text NOT NULL,
    failure_reason text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_payment_intents_status ON payment_intents(status);
CREATE INDEX IF NOT EXISTS idx_payment_intents_provider_intent_id ON payment_intents(provider_intent_id);
CREATE INDEX IF NOT EXISTS idx_payment_webhook_events_order_id ON payment_webhook_events(order_id);
CREATE INDEX IF NOT EXISTS idx_connect_accounts_stripe_account_id ON connect_accounts(stripe_account_id);
CREATE INDEX IF NOT EXISTS idx_payment_releases_payment_intent_id ON payment_releases(payment_intent_id);
CREATE INDEX IF NOT EXISTS idx_payment_releases_seller_user_id ON payment_releases(seller_user_id);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'orders_payment_intent_id_fkey'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_payment_intent_id_fkey FOREIGN KEY (payment_intent_id) REFERENCES payment_intents(payment_intent_id) ON DELETE SET NULL;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'payment_intents_order_id_fkey'
    ) THEN
        ALTER TABLE payment_intents
            ADD CONSTRAINT payment_intents_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'payment_webhook_events_payment_intent_id_fkey'
    ) THEN
        ALTER TABLE payment_webhook_events
            ADD CONSTRAINT payment_webhook_events_payment_intent_id_fkey FOREIGN KEY (payment_intent_id) REFERENCES payment_intents(payment_intent_id) ON DELETE SET NULL;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'connect_accounts_user_id_fkey'
    ) THEN
        ALTER TABLE connect_accounts
            ADD CONSTRAINT connect_accounts_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'payment_releases_order_id_fkey'
    ) THEN
        ALTER TABLE payment_releases
            ADD CONSTRAINT payment_releases_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'payment_releases_payment_intent_id_fkey'
    ) THEN
        ALTER TABLE payment_releases
            ADD CONSTRAINT payment_releases_payment_intent_id_fkey FOREIGN KEY (payment_intent_id) REFERENCES payment_intents(payment_intent_id) ON DELETE RESTRICT;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'payment_releases_seller_user_id_fkey'
    ) THEN
        ALTER TABLE payment_releases
            ADD CONSTRAINT payment_releases_seller_user_id_fkey FOREIGN KEY (seller_user_id) REFERENCES users(user_id) ON DELETE RESTRICT;
    END IF;
END $$;
