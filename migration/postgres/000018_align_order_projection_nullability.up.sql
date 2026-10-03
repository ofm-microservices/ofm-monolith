-- Match canonical order-service nullability while retaining the monolith's
-- explicit seller_user_id compatibility alias.
ALTER TABLE orders
    ALTER COLUMN saga_id SET NOT NULL,
    ALTER COLUMN gig_id SET NOT NULL,
    ALTER COLUMN package_id SET NOT NULL,
    ALTER COLUMN seller_username DROP NOT NULL;

ALTER TABLE order_gig_snapshot
    ALTER COLUMN seller_username DROP NOT NULL,
    ALTER COLUMN picture_file_id DROP NOT NULL;
