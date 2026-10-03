-- Numeric-only legacy projection cutover.
-- The projection is intentionally rebuilt empty: UUIDs belong to the mapping
-- registry, never to legacy entity tables or their foreign keys.
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT conrelid::regclass AS table_name, conname
        FROM pg_constraint
        WHERE connamespace = 'public'::regnamespace
          AND conrelid::regclass::text NOT IN (
            'migration_id_mapping','migration_event_payloads','processed_events',
            'migration_pending_projections','migration_projection_failures',
            'migration_identity_reconciliation','monolith_schema_migrations'
          )
    LOOP
        EXECUTE format('ALTER TABLE %s DROP CONSTRAINT IF EXISTS %I CASCADE', c.table_name, c.conname);
    END LOOP;
END $$;

DROP TABLE IF EXISTS monolith_numeric_ids;

DO $$
DECLARE
    t text;
BEGIN
    FOR t IN
        SELECT tablename
        FROM pg_tables
        WHERE schemaname = 'public'
          AND tablename NOT IN (
            'monolith_schema_migrations', 'migration_id_mapping',
            'migration_event_payloads', 'processed_events',
            'migration_pending_projections', 'migration_projection_failures',
            'migration_identity_reconciliation'
          )
    LOOP
        EXECUTE format('TRUNCATE TABLE %I RESTART IDENTITY CASCADE', t);
    END LOOP;
END $$;

DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT table_name,
               string_agg(format('ALTER COLUMN %I TYPE BIGINT USING NULL::BIGINT', column_name), ', ') AS alterations
        FROM information_schema.columns
        WHERE table_schema = 'public'
          AND data_type = 'uuid'
          AND table_name <> 'migration_id_mapping'
        GROUP BY table_name
    LOOP
        EXECUTE format('ALTER TABLE %I %s', c.table_name, c.alterations);
    END LOOP;
END $$;

-- Saga/session IDs are entity IDs too. Event journal identifiers remain text
-- because they identify Kafka records, not projected entities.
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT table_name,
               string_agg(format('ALTER COLUMN %I TYPE BIGINT USING NULL::BIGINT', column_name), ', ') AS alterations
        FROM information_schema.columns
        WHERE table_schema = 'public'
          AND data_type = 'text'
          AND table_name IN ('registration_saga_sessions','registration_saga_steps','order_saga_sessions','order_saga_steps')
          AND column_name IN ('session_id','client_id','user_id','saga_id','order_id','buyer_id','seller_id','gig_id','package_id')
        GROUP BY table_name
    LOOP
        EXECUTE format('ALTER TABLE %I %s', c.table_name, c.alterations);
    END LOOP;
END $$;

-- Recreate primary keys after the UUID columns have been converted.
ALTER TABLE users ADD PRIMARY KEY (user_id);
ALTER TABLE categories ADD PRIMARY KEY (category_id);
ALTER TABLE services ADD PRIMARY KEY (gig_id);
ALTER TABLE packages ADD PRIMARY KEY (package_id);
ALTER TABLE service_questions ADD PRIMARY KEY (question_id);
ALTER TABLE services_files ADD PRIMARY KEY (media_id);
ALTER TABLE signup_sessions ADD PRIMARY KEY (session_id);
ALTER TABLE orders ADD PRIMARY KEY (order_id);
ALTER TABLE reviews ADD PRIMARY KEY (review_id);
ALTER TABLE files ADD PRIMARY KEY (file_id);
ALTER TABLE payment_intents ADD PRIMARY KEY (payment_intent_id);
ALTER TABLE payment_releases ADD PRIMARY KEY (payment_release_id);
ALTER TABLE auth_credentials ADD PRIMARY KEY (user_id);
ALTER TABLE refresh_tokens ADD PRIMARY KEY (refresh_token_id);
ALTER TABLE auth_refresh_tokens ADD PRIMARY KEY (token_id);
ALTER TABLE email_verification_codes ADD PRIMARY KEY (email_verification_code_id);
ALTER TABLE auth_user_roles ADD PRIMARY KEY (user_id, role);
ALTER TABLE payment_webhook_events ADD PRIMARY KEY (event_id);
ALTER TABLE chats_by_order ADD PRIMARY KEY (order_id);
ALTER TABLE chat_messages_by_id ADD PRIMARY KEY (message_id);
ALTER TABLE chat_messages_by_order ADD PRIMARY KEY (order_id, message_id);
ALTER TABLE order_requirement_answers ADD PRIMARY KEY (order_id, question_id);
ALTER TABLE order_question_snapshots ADD PRIMARY KEY (order_id, question_id);
ALTER TABLE order_attachments ADD PRIMARY KEY (order_id, attachment_id);
ALTER TABLE order_buyer_messages ADD PRIMARY KEY (order_id);
ALTER TABLE order_deliveries ADD PRIMARY KEY (order_id);
ALTER TABLE order_delivery_files ADD PRIMARY KEY (order_id, file_id);
ALTER TABLE order_disputes ADD PRIMARY KEY (order_id);
ALTER TABLE order_gig_snapshot ADD PRIMARY KEY (order_id);
ALTER TABLE order_checkout_sessions ADD PRIMARY KEY (order_id);
ALTER TABLE order_revision_requests ADD PRIMARY KEY (order_id);
ALTER TABLE connect_accounts ADD PRIMARY KEY (user_id);
ALTER TABLE registration_saga_projection ADD PRIMARY KEY (registration_id);
ALTER TABLE order_saga_projection ADD PRIMARY KEY (order_id);
