ALTER TABLE services ADD COLUMN IF NOT EXISTS picture_file_id uuid;
ALTER TABLE services ADD COLUMN IF NOT EXISTS picture_url text NOT NULL DEFAULT '';
ALTER TABLE services ADD COLUMN IF NOT EXISTS seller_username text NOT NULL DEFAULT '';
