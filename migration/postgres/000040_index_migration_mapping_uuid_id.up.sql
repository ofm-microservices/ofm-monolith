-- NumericIDBoundary resolves UUIDs without an entity_type predicate. The
-- primary key starts with entity_type, so it cannot serve those lookups.
CREATE INDEX IF NOT EXISTS migration_id_mapping_uuid_id_idx
    ON migration_id_mapping (uuid_id);
