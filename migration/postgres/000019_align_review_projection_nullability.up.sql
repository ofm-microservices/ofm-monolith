-- Review-service permits missing denormalized usernames while the canonical
-- review identity and rating remain required.
ALTER TABLE reviews
    ALTER COLUMN seller_username DROP NOT NULL,
    ALTER COLUMN buyer_username DROP NOT NULL;
