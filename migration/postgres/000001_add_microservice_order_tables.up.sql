CREATE TABLE IF NOT EXISTS order_requirement_answers (
    order_id uuid NOT NULL,
    question_id uuid NOT NULL,
    answer_value text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (order_id, question_id)
);

CREATE TABLE IF NOT EXISTS order_buyer_messages (
    order_id uuid NOT NULL PRIMARY KEY,
    message text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS order_deliveries (
    order_id uuid NOT NULL PRIMARY KEY,
    seller_id uuid NOT NULL,
    delivery_message text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS order_delivery_files (
    order_id uuid NOT NULL,
    file_id text NOT NULL,
    sort_order int4 NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (order_id, file_id)
);

CREATE TABLE IF NOT EXISTS order_disputes (
    order_id uuid NOT NULL PRIMARY KEY,
    buyer_id uuid NOT NULL,
    reason text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
