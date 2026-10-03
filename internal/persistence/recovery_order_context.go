package persistence

import "context"

// UpsertRecoveryOrderContext stores only the participant context required by
// monolith fallback commands; it deliberately does not project the order.
func UpsertRecoveryOrderContext(ctx context.Context, exec SQLExecutor, orderID, buyerID, sellerID int64, gigID, packageID *int64, status string) error {
	_, err := exec.ExecContext(ctx, `INSERT INTO migration_recovery_order_context (order_id,buyer_id,seller_user_id,gig_id,package_id,status,updated_at) VALUES ($1,$2,$3,$4,$5,$6,now()) ON CONFLICT (order_id) DO UPDATE SET buyer_id=EXCLUDED.buyer_id,seller_user_id=EXCLUDED.seller_user_id,gig_id=COALESCE(EXCLUDED.gig_id,migration_recovery_order_context.gig_id),package_id=COALESCE(EXCLUDED.package_id,migration_recovery_order_context.package_id),status=EXCLUDED.status,updated_at=now()`, orderID, buyerID, sellerID, gigID, packageID, status)
	return err
}
