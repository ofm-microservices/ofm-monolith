-- Final numeric FK pass. Type conversion is owned by 026; this migration is
-- deliberately idempotent and only restores the constraints after cutover.
DO $$
BEGIN
  -- Migration 026 may already have converted this column.  Comparing a
  -- bigint column with '' makes PostgreSQL cast the empty string to bigint,
  -- so only perform the text-to-numeric conversion when it is still needed.
  IF (SELECT data_type
      FROM information_schema.columns
      WHERE table_schema = current_schema()
        AND table_name = 'services_files'
        AND column_name = 'file_id') = 'bigint' THEN
    ALTER TABLE services_files ALTER COLUMN file_id DROP DEFAULT;
  ELSE
    ALTER TABLE services_files
      ALTER COLUMN file_id DROP DEFAULT,
      ALTER COLUMN file_id TYPE BIGINT
        USING NULLIF(BTRIM(file_id::text), '')::BIGINT;
  END IF;
END
$$;

DO $$
DECLARE
  item RECORD;
BEGIN
  -- The legacy importer stores optional foreign keys as empty text. Convert
  -- those columns before recreating numeric foreign-key constraints.
  FOR item IN
    SELECT * FROM (VALUES
      ('users', 'avatar_id'),
      ('order_attachments', 'file_id'),
      ('order_delivery_files', 'file_id'),
      ('order_gig_snapshot', 'picture_file_id'),
      ('order_saga_sessions', 'picture_file_id')
    ) AS columns_to_convert(table_name, column_name)
  LOOP
    IF (SELECT data_type
        FROM information_schema.columns
        WHERE table_schema = current_schema()
          AND table_name = item.table_name
          AND column_name = item.column_name) <> 'bigint' THEN
      EXECUTE format(
        'ALTER TABLE %I ALTER COLUMN %I DROP DEFAULT',
        item.table_name, item.column_name);
      EXECUTE format(
        'ALTER TABLE %I ALTER COLUMN %I TYPE BIGINT USING NULLIF(BTRIM(%I::text), '''')::BIGINT',
        item.table_name, item.column_name, item.column_name);
    END IF;
  END LOOP;
END
$$;

ALTER TABLE users DROP CONSTRAINT IF EXISTS users_avatar_file_id_fkey;
ALTER TABLE services_files DROP CONSTRAINT IF EXISTS services_files_file_id_fkey;
ALTER TABLE order_attachments DROP CONSTRAINT IF EXISTS order_attachments_file_id_fkey;
ALTER TABLE order_delivery_files DROP CONSTRAINT IF EXISTS order_delivery_files_file_id_fkey;
ALTER TABLE order_gig_snapshot DROP CONSTRAINT IF EXISTS order_gig_snapshot_picture_file_id_fkey;
ALTER TABLE order_saga_sessions DROP CONSTRAINT IF EXISTS order_saga_sessions_picture_file_id_fkey;

ALTER TABLE users ADD CONSTRAINT users_avatar_file_id_fkey
  FOREIGN KEY (avatar_id) REFERENCES files(file_id);
ALTER TABLE services_files ADD CONSTRAINT services_files_file_id_fkey
  FOREIGN KEY (file_id) REFERENCES files(file_id);
ALTER TABLE order_attachments ADD CONSTRAINT order_attachments_file_id_fkey
  FOREIGN KEY (file_id) REFERENCES files(file_id);
ALTER TABLE order_delivery_files ADD CONSTRAINT order_delivery_files_file_id_fkey
  FOREIGN KEY (file_id) REFERENCES files(file_id);
ALTER TABLE order_gig_snapshot ADD CONSTRAINT order_gig_snapshot_picture_file_id_fkey
  FOREIGN KEY (picture_file_id) REFERENCES files(file_id);
ALTER TABLE order_saga_sessions ADD CONSTRAINT order_saga_sessions_picture_file_id_fkey
  FOREIGN KEY (picture_file_id) REFERENCES files(file_id);
