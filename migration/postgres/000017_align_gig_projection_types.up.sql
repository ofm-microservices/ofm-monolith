-- Align gig projections with the canonical gig-service storage contract.
-- Service identifiers are opaque text (not necessarily UUIDs), and prices use
-- BIGINT. Existing legacy UUID values are preserved as their text form.
-- Drop the old numeric file FK before any type-alignment DDL. Yugabyte validates
-- dependent constraints during ALTER TYPE, even when the drop appears later.
ALTER TABLE services_files
    DROP CONSTRAINT IF EXISTS services_files_file_id_fkey;

ALTER TABLE services
    ALTER COLUMN picture_file_id TYPE text USING picture_file_id::text;

UPDATE services SET picture_file_id = '' WHERE picture_file_id IS NULL;
ALTER TABLE services
    ALTER COLUMN picture_file_id SET DEFAULT '',
    ALTER COLUMN picture_file_id SET NOT NULL;

ALTER TABLE packages
    ALTER COLUMN price_cents TYPE bigint USING price_cents::bigint;

-- This historical alignment temporarily changes the reference to TEXT. The
-- numeric cutover migrations recreate the BIGINT foreign key afterwards.
ALTER TABLE services_files
    ALTER COLUMN file_id TYPE text USING file_id::text;

UPDATE services_files SET file_id = '' WHERE file_id IS NULL;
ALTER TABLE services_files
    ALTER COLUMN file_id SET DEFAULT '',
    ALTER COLUMN file_id SET NOT NULL;
