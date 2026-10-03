-- Recovery may materialize a user reference before the user's avatar exists.
-- The legacy table must allow that partial identity row.
ALTER TABLE users
    ALTER COLUMN avatar_id DROP NOT NULL,
    ALTER COLUMN avatar_id DROP DEFAULT;
