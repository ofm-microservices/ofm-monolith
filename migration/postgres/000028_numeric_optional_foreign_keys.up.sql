-- Optional entity references must use the numeric projection key. Empty
-- values from partial CDC snapshots become NULL instead of an invalid ID.
ALTER TABLE services
  ALTER COLUMN picture_file_id DROP NOT NULL,
  ALTER COLUMN picture_file_id DROP DEFAULT,
  ALTER COLUMN picture_file_id TYPE BIGINT
    USING NULLIF(picture_file_id, '')::BIGINT;
