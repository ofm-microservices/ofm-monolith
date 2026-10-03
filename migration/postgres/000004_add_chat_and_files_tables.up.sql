CREATE TABLE IF NOT EXISTS chats_by_order (
    order_id uuid NOT NULL PRIMARY KEY,
    buyer_id uuid NOT NULL,
    seller_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'open',
    close_reason text NOT NULL DEFAULT '',
    last_message_at timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS chat_messages_by_order (
    order_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    message_id uuid NOT NULL,
    sender_user_id uuid NOT NULL,
    message_type text NOT NULL,
    ciphertext text NOT NULL DEFAULT '',
    has_text boolean NOT NULL DEFAULT false,
    deleted boolean NOT NULL DEFAULT false,
    edited boolean NOT NULL DEFAULT false,
    attachments_json text NOT NULL DEFAULT '[]',
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (order_id, created_at, message_id)
);

CREATE TABLE IF NOT EXISTS chat_messages_by_id (
    order_id uuid NOT NULL,
    message_id uuid NOT NULL PRIMARY KEY,
    sender_user_id uuid NOT NULL,
    message_type text NOT NULL,
    ciphertext text NOT NULL DEFAULT '',
    has_text boolean NOT NULL DEFAULT false,
    deleted boolean NOT NULL DEFAULT false,
    edited boolean NOT NULL DEFAULT false,
    attachments_json text NOT NULL DEFAULT '[]',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS files (
    file_id uuid NOT NULL PRIMARY KEY,
    owner_id uuid NOT NULL,
    filename text NOT NULL,
    extension text NOT NULL DEFAULT '',
    content_type text NOT NULL,
    bucket text NOT NULL,
    storage_path text NOT NULL,
    size_bytes bigint NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'chats_by_order_order_id_fkey'
    ) THEN
        ALTER TABLE chats_by_order
            ADD CONSTRAINT chats_by_order_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'chats_by_order_buyer_id_fkey'
    ) THEN
        ALTER TABLE chats_by_order
            ADD CONSTRAINT chats_by_order_buyer_id_fkey FOREIGN KEY (buyer_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'chats_by_order_seller_id_fkey'
    ) THEN
        ALTER TABLE chats_by_order
            ADD CONSTRAINT chats_by_order_seller_id_fkey FOREIGN KEY (seller_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'chat_messages_by_order_order_id_fkey'
    ) THEN
        ALTER TABLE chat_messages_by_order
            ADD CONSTRAINT chat_messages_by_order_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'chat_messages_by_order_sender_user_id_fkey'
    ) THEN
        ALTER TABLE chat_messages_by_order
            ADD CONSTRAINT chat_messages_by_order_sender_user_id_fkey FOREIGN KEY (sender_user_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'chat_messages_by_id_order_id_fkey'
    ) THEN
        ALTER TABLE chat_messages_by_id
            ADD CONSTRAINT chat_messages_by_id_order_id_fkey FOREIGN KEY (order_id) REFERENCES orders(order_id) ON DELETE CASCADE;
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'chat_messages_by_id_sender_user_id_fkey'
    ) THEN
        ALTER TABLE chat_messages_by_id
            ADD CONSTRAINT chat_messages_by_id_sender_user_id_fkey FOREIGN KEY (sender_user_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM information_schema.table_constraints WHERE constraint_name = 'files_owner_id_fkey'
    ) THEN
        ALTER TABLE files
            ADD CONSTRAINT files_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users(user_id) ON DELETE CASCADE;
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS chat_messages_by_order_created_at_idx ON chat_messages_by_order (order_id, created_at DESC, message_id DESC);
CREATE INDEX IF NOT EXISTS chat_messages_by_id_order_idx ON chat_messages_by_id (order_id, created_at DESC, message_id DESC);
CREATE INDEX IF NOT EXISTS files_owner_id_idx ON files (owner_id);
