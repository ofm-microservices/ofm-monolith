DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'users' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE users ADD CONSTRAINT users_pkey PRIMARY KEY (user_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'services' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE services ADD CONSTRAINT services_pkey PRIMARY KEY (gig_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'packages' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE packages ADD CONSTRAINT packages_pkey PRIMARY KEY (package_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'service_questions' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE service_questions ADD CONSTRAINT service_questions_pkey PRIMARY KEY (question_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'services_files' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE services_files ADD CONSTRAINT services_files_pkey PRIMARY KEY (media_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'orders' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE orders ADD CONSTRAINT orders_pkey PRIMARY KEY (order_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'reviews' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE reviews ADD CONSTRAINT reviews_pkey PRIMARY KEY (review_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'signup_sessions' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE signup_sessions ADD CONSTRAINT signup_sessions_pkey PRIMARY KEY (session_id);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints
        WHERE table_name = 'auth_refresh_tokens' AND constraint_type = 'PRIMARY KEY'
    ) THEN
        ALTER TABLE auth_refresh_tokens ADD CONSTRAINT auth_refresh_tokens_pkey PRIMARY KEY (token_id);
    END IF;
END $$;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'signup_sessions_user_id_fkey'
    ) THEN
        ALTER TABLE signup_sessions
            ADD CONSTRAINT signup_sessions_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(user_id) ON DELETE SET NULL;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'auth_refresh_tokens_user_id_fkey'
    ) THEN
        ALTER TABLE auth_refresh_tokens
            ADD CONSTRAINT auth_refresh_tokens_user_id_fkey FOREIGN KEY (user_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'services_seller_user_id_fkey'
    ) THEN
        ALTER TABLE services
            ADD CONSTRAINT services_seller_user_id_fkey FOREIGN KEY (seller_user_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'services_category_id_fkey'
    ) THEN
        ALTER TABLE services
            ADD CONSTRAINT services_category_id_fkey FOREIGN KEY (category_id) REFERENCES categories(category_id) ON DELETE SET NULL;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'packages_gig_id_fkey'
    ) THEN
        ALTER TABLE packages
            ADD CONSTRAINT packages_gig_id_fkey FOREIGN KEY (gig_id) REFERENCES services(gig_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'service_questions_gig_id_fkey'
    ) THEN
        ALTER TABLE service_questions
            ADD CONSTRAINT service_questions_gig_id_fkey FOREIGN KEY (gig_id) REFERENCES services(gig_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'services_files_gig_id_fkey'
    ) THEN
        ALTER TABLE services_files
            ADD CONSTRAINT services_files_gig_id_fkey FOREIGN KEY (gig_id) REFERENCES services(gig_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'orders_buyer_id_fkey'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_buyer_id_fkey FOREIGN KEY (buyer_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'orders_seller_user_id_fkey'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_seller_user_id_fkey FOREIGN KEY (seller_user_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'orders_gig_id_fkey'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_gig_id_fkey FOREIGN KEY (gig_id) REFERENCES services(gig_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'orders_package_id_fkey'
    ) THEN
        ALTER TABLE orders
            ADD CONSTRAINT orders_package_id_fkey FOREIGN KEY (package_id) REFERENCES packages(package_id) ON DELETE SET NULL;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'reviews_order_id_fkey'
    ) THEN
        ALTER TABLE reviews
            ADD CONSTRAINT reviews_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'reviews_gig_id_fkey'
    ) THEN
        ALTER TABLE reviews
            ADD CONSTRAINT reviews_gig_id_fkey FOREIGN KEY (gig_id) REFERENCES services(gig_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'reviews_buyer_id_fkey'
    ) THEN
        ALTER TABLE reviews
            ADD CONSTRAINT reviews_buyer_id_fkey FOREIGN KEY (buyer_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'reviews_seller_user_id_fkey'
    ) THEN
        ALTER TABLE reviews
            ADD CONSTRAINT reviews_seller_user_id_fkey FOREIGN KEY (seller_user_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_requirement_answers_order_id_fkey'
    ) THEN
        ALTER TABLE order_requirement_answers
            ADD CONSTRAINT order_requirement_answers_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_requirement_answers_question_id_fkey'
    ) THEN
        ALTER TABLE order_requirement_answers
            ADD CONSTRAINT order_requirement_answers_question_id_fkey FOREIGN KEY (question_id) REFERENCES service_questions(question_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_buyer_messages_order_id_fkey'
    ) THEN
        ALTER TABLE order_buyer_messages
            ADD CONSTRAINT order_buyer_messages_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_deliveries_order_id_fkey'
    ) THEN
        ALTER TABLE order_deliveries
            ADD CONSTRAINT order_deliveries_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_deliveries_seller_id_fkey'
    ) THEN
        ALTER TABLE order_deliveries
            ADD CONSTRAINT order_deliveries_seller_id_fkey FOREIGN KEY (seller_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_delivery_files_order_id_fkey'
    ) THEN
        ALTER TABLE order_delivery_files
            ADD CONSTRAINT order_delivery_files_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_disputes_order_id_fkey'
    ) THEN
        ALTER TABLE order_disputes
            ADD CONSTRAINT order_disputes_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'order_disputes_buyer_id_fkey'
    ) THEN
        ALTER TABLE order_disputes
            ADD CONSTRAINT order_disputes_buyer_id_fkey FOREIGN KEY (buyer_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;
END $$;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_indexes WHERE tablename = 'users' AND indexname = 'users_email_key'
    ) THEN
        CREATE UNIQUE INDEX users_email_key ON users (email);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_indexes WHERE tablename = 'users' AND indexname = 'users_username_key'
    ) THEN
        CREATE UNIQUE INDEX users_username_key ON users (username);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_indexes WHERE tablename = 'services' AND indexname = 'services_slug_key'
    ) THEN
        CREATE UNIQUE INDEX services_slug_key ON services (slug);
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_indexes WHERE tablename = 'auth_refresh_tokens' AND indexname = 'auth_refresh_tokens_refresh_token_key'
    ) THEN
        CREATE UNIQUE INDEX auth_refresh_tokens_refresh_token_key ON auth_refresh_tokens (refresh_token);
    END IF;
END $$;
