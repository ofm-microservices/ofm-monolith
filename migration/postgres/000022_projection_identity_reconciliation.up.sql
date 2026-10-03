-- Reconciliation is deliberately limited to numeric legacy boundaries. The
-- UUID-backed projection tables are already canonical and require no mapping.
CREATE TABLE IF NOT EXISTS migration_identity_reconciliation (
    entity_type TEXT PRIMARY KEY,
    canonical_key_type TEXT NOT NULL,
    mapping_required BOOLEAN NOT NULL,
    reconciled_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    notes TEXT NOT NULL DEFAULT ''
);

INSERT INTO migration_identity_reconciliation (entity_type, canonical_key_type, mapping_required, notes)
VALUES
 ('users','uuid',false,'users.user_id is UUID-backed'),
 ('gigs','uuid',false,'services.gig_id is UUID-backed'),
 ('orders','uuid',false,'orders.order_id is UUID-backed'),
 ('reviews','uuid',false,'reviews.review_id is UUID-backed'),
 ('categories','numeric',true,'numeric legacy boundary; resolve only when canonical UUID is present')
ON CONFLICT (entity_type) DO UPDATE SET canonical_key_type=EXCLUDED.canonical_key_type,
 mapping_required=EXCLUDED.mapping_required,notes=EXCLUDED.notes,reconciled_at=NOW();
