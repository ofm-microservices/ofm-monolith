package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/jmoiron/sqlx"
)

// EnsureNumericChatOrder materializes only the numeric foreign-key references
// required by the mapping-only chat projection. It is not a business-order
// projection; canonical order state remains owned by the order service.
func EnsureNumericChatOrder(ctx context.Context, exec *sqlx.Tx, orderID, buyerID, sellerID string) error {
	var gigID, packageID int64
	if err := exec.QueryRowxContext(ctx, `SELECT gig_id,package_id FROM migration_recovery_order_context WHERE order_id=$1`, orderID).Scan(&gigID, &packageID); err != nil {
		return fmt.Errorf("load numeric chat order context: %w", err)
	}
	if _, err := exec.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,title,short_info,description,status,created_at,updated_at) VALUES ($1,$2,$3,'Recovery gig','','','draft',now(),now()) ON CONFLICT (gig_id) DO NOTHING`, gigID, sellerID, "recovery-gig-"+strconv.FormatInt(gigID, 10)); err != nil {
		return fmt.Errorf("materialize chat gig reference: %w", err)
	}
	if _, err := exec.ExecContext(ctx, `INSERT INTO packages (package_id,gig_id,tier,description,created_at,updated_at) VALUES ($1,$2,'recovery','',now(),now()) ON CONFLICT (package_id) DO NOTHING`, packageID, gigID); err != nil {
		return fmt.Errorf("materialize chat package reference: %w", err)
	}
	if _, err := exec.ExecContext(ctx, `INSERT INTO orders (order_id,saga_id,buyer_id,seller_user_id,gig_id,package_id,status,created_at,updated_at) VALUES ($1,$1,$2,$3,$4,$5,'recovery_pending',now(),now()) ON CONFLICT (order_id) DO NOTHING`, orderID, buyerID, sellerID, gigID, packageID); err != nil {
		return fmt.Errorf("materialize chat order reference: %w", err)
	}
	return nil
}

// EnsureFallbackChat reconstructs the minimal order-chat aggregate required by
// a recovery write. Chat projections are mapping-only, so a fallback message
// must bootstrap the numeric chat row from the already projected order.
func (s *Store) EnsureFallbackChat(ctx context.Context, orderExternal, userExternal string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("fallback chat store is unavailable")
	}
	ids, err := s.NumericIDs()
	if err != nil {
		return err
	}
	orderID, err := ids.Resolve(ctx, "order", orderExternal)
	if err != nil {
		return fmt.Errorf("resolve fallback chat order: %w", err)
	}
	userID, err := ids.Resolve(ctx, "user", userExternal)
	if err != nil {
		return fmt.Errorf("resolve fallback chat participant: %w", err)
	}
	var buyerID, sellerID, gigID, packageID int64
	if err := s.db.QueryRowContext(ctx, `SELECT buyer_id, seller_user_id, gig_id, package_id FROM migration_recovery_order_context WHERE order_id=$1`, orderID).Scan(&buyerID, &sellerID, &gigID, &packageID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("fallback chat order %d is not projected", orderID)
		}
		return fmt.Errorf("load fallback chat order: %w", err)
	}
	if userID != buyerID && userID != sellerID {
		return fmt.Errorf("fallback chat participant %d is not an order participant", userID)
	}
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin fallback chat transaction: %w", err)
	}
	defer tx.Rollback()
	if gigID == 0 || packageID == 0 {
		return fmt.Errorf("fallback chat order %d lacks gig/package context", orderID)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,title,short_info,description,status,created_at,updated_at) VALUES ($1,$2,$3,'Recovery gig','','','draft',now(),now()) ON CONFLICT (gig_id) DO NOTHING`, gigID, sellerID, fmt.Sprintf("recovery-gig-%d", gigID)); err != nil {
		return fmt.Errorf("materialize fallback gig reference: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO packages (package_id,gig_id,tier,description,created_at,updated_at) VALUES ($1,$2,'recovery','',now(),now()) ON CONFLICT (package_id) DO NOTHING`, packageID, gigID); err != nil {
		return fmt.Errorf("materialize fallback package reference: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO orders (order_id,saga_id,buyer_id,seller_user_id,gig_id,package_id,status,created_at,updated_at) VALUES ($1,$1,$2,$3,$4,$5,$6,now(),now()) ON CONFLICT (order_id) DO NOTHING`, orderID, buyerID, sellerID, gigID, packageID, "recovery_pending"); err != nil {
		return fmt.Errorf("materialize fallback order reference: %w", err)
	}
	if err := EnsureChatWithExecutor(ctx, tx, strconv.FormatInt(orderID, 10), strconv.FormatInt(buyerID, 10), strconv.FormatInt(sellerID, 10), "open"); err != nil {
		return fmt.Errorf("bootstrap fallback chat: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit fallback chat: %w", err)
	}
	return nil
}

// EnsureFallbackChatTx performs the chat bootstrap on an existing fallback
// transaction. The recovery envelope, legacy references, and chat row then
// commit or roll back together.
func (s *Store) EnsureFallbackChatTx(ctx context.Context, tx *sqlx.Tx, orderExternal, userExternal string) error {
	if s == nil || tx == nil {
		return fmt.Errorf("fallback chat transaction is unavailable")
	}
	resolve := func(entity, value string) (int64, error) {
		if id, err := strconv.ParseInt(orderExternal, 10, 64); entity == "order" && err == nil && id > 0 {
			return id, nil
		}
		if id, err := strconv.ParseInt(value, 10, 64); err == nil && id > 0 {
			return id, nil
		}
		var id int64
		if err := tx.GetContext(ctx, &id, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid`, entity, value); err != nil {
			return 0, err
		}
		return id, nil
	}
	orderID, err := resolve("order", orderExternal)
	if err != nil {
		return fmt.Errorf("resolve fallback chat order: %w", err)
	}
	userID, err := resolve("user", userExternal)
	if err != nil {
		return fmt.Errorf("resolve fallback chat participant: %w", err)
	}
	var buyerID, sellerID, gigID, packageID int64
	if err := tx.QueryRowxContext(ctx, `SELECT buyer_id, seller_user_id, gig_id, package_id FROM migration_recovery_order_context WHERE order_id=$1`, orderID).Scan(&buyerID, &sellerID, &gigID, &packageID); err != nil {
		return fmt.Errorf("load fallback chat order: %w", err)
	}
	if userID != buyerID && userID != sellerID {
		return fmt.Errorf("fallback chat participant %d is not an order participant", userID)
	}
	if gigID == 0 || packageID == 0 {
		return fmt.Errorf("fallback chat order %d lacks gig/package context", orderID)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,title,short_info,description,status,created_at,updated_at) VALUES ($1,$2,$3,'Recovery gig','','','draft',now(),now()) ON CONFLICT (gig_id) DO NOTHING`, gigID, sellerID, fmt.Sprintf("recovery-gig-%d", gigID)); err != nil {
		return fmt.Errorf("materialize fallback gig reference: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO packages (package_id,gig_id,tier,description,created_at,updated_at) VALUES ($1,$2,'recovery','',now(),now()) ON CONFLICT (package_id) DO NOTHING`, packageID, gigID); err != nil {
		return fmt.Errorf("materialize fallback package reference: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO orders (order_id,saga_id,buyer_id,seller_user_id,gig_id,package_id,status,created_at,updated_at) VALUES ($1,$1,$2,$3,$4,$5,'recovery_pending',now(),now()) ON CONFLICT (order_id) DO NOTHING`, orderID, buyerID, sellerID, gigID, packageID); err != nil {
		return fmt.Errorf("materialize fallback order reference: %w", err)
	}
	if err := EnsureChatWithExecutor(ctx, tx, strconv.FormatInt(orderID, 10), strconv.FormatInt(buyerID, 10), strconv.FormatInt(sellerID, 10), "open"); err != nil {
		return fmt.Errorf("bootstrap fallback chat: %w", err)
	}
	return nil
}

// FallbackChatParticipants resolves the UUID participants needed by the chat
// recovery command from the legacy order context and migration mapping.
func (s *Store) FallbackChatParticipants(ctx context.Context, orderExternal string) (string, string, error) {
	if s == nil || s.db == nil {
		return "", "", fmt.Errorf("fallback chat store is unavailable")
	}
	ids, err := s.NumericIDs()
	if err != nil {
		return "", "", err
	}
	orderID, err := ids.Resolve(ctx, "order", orderExternal)
	if err != nil {
		return "", "", fmt.Errorf("resolve fallback chat order: %w", err)
	}
	var buyerID, sellerID int64
	if err := s.db.QueryRowContext(ctx, `SELECT buyer_id,seller_user_id FROM migration_recovery_order_context WHERE order_id=$1`, orderID).Scan(&buyerID, &sellerID); err != nil {
		return "", "", fmt.Errorf("load fallback chat participants: %w", err)
	}
	resolve := func(legacyID int64) (string, error) {
		var uuidID string
		if err := s.db.GetContext(ctx, &uuidID, `SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type='user' AND legacy_id=$1`, legacyID); err != nil {
			return "", fmt.Errorf("resolve user mapping %d: %w", legacyID, err)
		}
		return uuidID, nil
	}
	buyerUUID, err := resolve(buyerID)
	if err != nil {
		return "", "", err
	}
	sellerUUID, err := resolve(sellerID)
	if err != nil {
		return "", "", err
	}
	return buyerUUID, sellerUUID, nil
}
