package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type fallbackChatOrderContextReader interface {
	GetContext(context.Context, any, string, ...any) error
}

// loadFallbackChatOrderContext resolves participants and product references
// from recovery metadata or the ordinary order projection. Normal orders do
// not necessarily have a row in the recovery-only side table.
func loadFallbackChatOrderContext(ctx context.Context, reader fallbackChatOrderContextReader, orderID int64, buyerID, sellerID, gigID, packageID *int64) error {
	var context struct {
		BuyerID   int64 `db:"buyer_id"`
		SellerID  int64 `db:"seller_user_id"`
		GigID     int64 `db:"gig_id"`
		PackageID int64 `db:"package_id"`
	}
	const recoveryQuery = `SELECT buyer_id, seller_user_id, COALESCE(gig_id,0) AS gig_id, COALESCE(package_id,0) AS package_id FROM migration_recovery_order_context WHERE order_id=$1`
	err := reader.GetContext(ctx, &context, recoveryQuery, orderID)
	if errors.Is(err, sql.ErrNoRows) {
		const orderQuery = `SELECT buyer_id, seller_user_id, COALESCE(gig_id,0) AS gig_id, COALESCE(package_id,0) AS package_id FROM orders WHERE order_id=$1`
		err = reader.GetContext(ctx, &context, orderQuery, orderID)
	}
	if err != nil {
		return fmt.Errorf("load recovery chat order context: %w", err)
	}
	*buyerID, *sellerID, *gigID, *packageID = context.BuyerID, context.SellerID, context.GigID, context.PackageID
	return nil
}
