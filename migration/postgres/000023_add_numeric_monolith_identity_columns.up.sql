-- Compatibility identity registry from the former dual-ID migration.
-- The authoritative registry is migration_id_mapping.  This migration must
-- remain safe when 000017 has already aligned legacy columns to TEXT; the
-- following numeric cutover (024+) owns the actual BIGINT schema transition.
CREATE TABLE IF NOT EXISTS monolith_numeric_ids (
    entity_type TEXT NOT NULL,
    external_uuid UUID NOT NULL,
    numeric_id BIGINT GENERATED ALWAYS AS IDENTITY,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (entity_type, external_uuid),
    UNIQUE (entity_type, numeric_id)
);

CREATE INDEX IF NOT EXISTS monolith_numeric_ids_external_idx
    ON monolith_numeric_ids (external_uuid);
