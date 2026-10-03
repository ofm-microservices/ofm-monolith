-- Additive compatibility columns and tables for the service-owned projection
-- shapes. Legacy names remain the monolith's canonical storage names.
ALTER TABLE users
    ADD COLUMN IF NOT EXISTS is_active boolean NOT NULL DEFAULT false,
    ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'pending_registration',
    ADD COLUMN IF NOT EXISTS avatar_id text NOT NULL DEFAULT '';

ALTER TABLE orders
    ADD COLUMN IF NOT EXISTS seller_username text NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS buyer_response_deadline timestamptz;

ALTER TABLE order_buyer_messages
    ADD COLUMN IF NOT EXISTS updated_at timestamptz NOT NULL DEFAULT now();

ALTER TABLE order_disputes
    ADD COLUMN IF NOT EXISTS initiator_user_id uuid,
    ADD COLUMN IF NOT EXISTS initiator_role text NOT NULL DEFAULT 'buyer',
    ADD COLUMN IF NOT EXISTS dispute_type text;

UPDATE order_disputes
SET initiator_user_id = buyer_id
WHERE initiator_user_id IS NULL;

ALTER TABLE reviews
    ADD COLUMN IF NOT EXISTS seller_id uuid,
    ADD COLUMN IF NOT EXISTS buyer_username text NOT NULL DEFAULT '';

UPDATE reviews
SET seller_id = seller_user_id
WHERE seller_id IS NULL;

CREATE TABLE IF NOT EXISTS order_gig_snapshot (
    order_id uuid PRIMARY KEY,
    gig_id uuid NOT NULL,
    gig_title text NOT NULL,
    package_id uuid NOT NULL,
    package_tier text NOT NULL,
    package_description text NOT NULL,
    package_delivery_days int NOT NULL,
    price_cents bigint NOT NULL,
    currency text NOT NULL,
    seller_username text NOT NULL DEFAULT '',
    picture_file_id text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS order_question_snapshots (
    order_id uuid NOT NULL,
    question_id uuid NOT NULL,
    text text NOT NULL,
    type text NOT NULL,
    required boolean NOT NULL DEFAULT false,
    options_json text NOT NULL DEFAULT '[]',
    sort_order int NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (order_id, question_id)
);

CREATE TABLE IF NOT EXISTS order_attachments (
    order_id uuid NOT NULL,
    attachment_id uuid NOT NULL,
    file_id text NOT NULL,
    sort_order int NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (order_id, attachment_id)
);

CREATE TABLE IF NOT EXISTS order_checkout_sessions (
    order_id uuid PRIMARY KEY,
    checkout_url text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS order_revision_requests (
    order_id uuid PRIMARY KEY,
    buyer_id uuid NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_gig_snapshot_order_id_fkey') THEN
        ALTER TABLE order_gig_snapshot ADD CONSTRAINT order_gig_snapshot_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_question_snapshots_order_id_fkey') THEN
        ALTER TABLE order_question_snapshots ADD CONSTRAINT order_question_snapshots_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_attachments_order_id_fkey') THEN
        ALTER TABLE order_attachments ADD CONSTRAINT order_attachments_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_checkout_sessions_order_id_fkey') THEN
        ALTER TABLE order_checkout_sessions ADD CONSTRAINT order_checkout_sessions_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_revision_requests_order_id_fkey') THEN
        ALTER TABLE order_revision_requests ADD CONSTRAINT order_revision_requests_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS idx_order_gig_snapshot_gig_id ON order_gig_snapshot(gig_id);
CREATE INDEX IF NOT EXISTS idx_order_question_snapshots_order_id ON order_question_snapshots(order_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_order_attachments_order_id ON order_attachments(order_id, sort_order);
CREATE INDEX IF NOT EXISTS idx_order_disputes_initiator_user_id ON order_disputes(initiator_user_id);
CREATE INDEX IF NOT EXISTS idx_reviews_seller_id_created_at ON reviews(seller_id, created_at DESC, review_id DESC);
