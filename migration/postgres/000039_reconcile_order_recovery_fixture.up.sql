-- Reconcile the seeded order-recovery fixture with the authoritative identity
-- registry.  The package row was pointing at legacy user id 19705, while its
-- migrated gig is registered as 158453.  Keeping the foreign legacy identity
-- here makes /orders/start fail before fallback can publish recovery.
UPDATE packages
SET gig_id = 158453,
    updated_at = NOW()
WHERE package_id = 158454
  AND gig_id = 19705
  AND EXISTS (
      SELECT 1
      FROM migration_id_mapping
      WHERE entity_type = 'gig'
        AND uuid_id = '01a01a47-d58f-7287-9187-1ff999a49968'::uuid
        AND legacy_id = 158453
  );
