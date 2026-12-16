package persistence

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// ReviewRepository owns review writes and canonical review projection.
type ReviewRepository struct{ store *Store }

// NewReviewRepository constructs a review repository over the shared store.
func NewReviewRepository(store *Store) *ReviewRepository {
	if store == nil {
		return nil
	}
	return &ReviewRepository{store: store}
}

// NewReviewRepositoryWithExecutor constructs a review repository for an
// existing transaction, used by inbound projection handlers.
func NewReviewRepositoryWithExecutor(exec SQLExecutor) *ReviewRepository {
	if exec == nil {
		return nil
	}
	return &ReviewRepository{}
}

// ReviewRecord is the storage-neutral review write model.
type ReviewRecord struct {
	ReviewID       string    `db:"review_id"`
	OrderID        string    `db:"order_id"`
	GigID          string    `db:"gig_id"`
	BuyerID        string    `db:"buyer_id"`
	SellerUserID   string    `db:"seller_user_id"`
	Content        string    `db:"content"`
	BuyerUsername  string    `db:"buyer_username"`
	SellerUsername string    `db:"seller_username"`
	Rating         int       `db:"rating"`
	CreatedAt      time.Time `db:"created_at"`
	Status         string    `db:"status"`
}

// LoadOrderOwnership loads order data required by the public review command.
func (r *ReviewRepository) LoadOrderOwnership(ctx context.Context, orderID string) (ReviewRecord, error) {
	var rec ReviewRecord
	orderID = strings.TrimSpace(orderID)
	legacyOrderID, err := strconv.ParseInt(orderID, 10, 64)
	if err != nil {
		canonicalOrderID, parseErr := uuid.Parse(orderID)
		if parseErr != nil {
			return rec, fmt.Errorf("parse review order ID: %w", parseErr)
		}
		if err := r.store.GetContext(ctx, &legacyOrderID, `
			SELECT legacy_id
			FROM migration_id_mapping
			WHERE entity_type = 'order' AND uuid_id = $1`, canonicalOrderID); err != nil {
			return rec, err
		}
	}
	// Mapping-only migration deliberately does not materialize the legacy
	// orders business projection. The recovery context is the compatibility
	// read model for fallback writes and contains the same ownership fields.
	// Resolve UUIDs through the composite mapping index above, then query using
	// the native numeric keys. Text casts and an OR/EXISTS predicate forced
	// PostgreSQL to scan the entire mapping table and recovery context for each
	// fallback review request.
	err = r.store.GetContext(ctx, &rec, `
		SELECT COALESCE(o.gig_id, c.gig_id) AS gig_id,
		       COALESCE(o.buyer_id, c.buyer_id) AS buyer_id,
		       COALESCE(o.seller_user_id, c.seller_user_id) AS seller_user_id,
		       COALESCE(o.status, c.status) AS status,
		       COALESCE(buyer.username, '') AS buyer_username,
		       COALESCE(seller.username, '') AS seller_username
		FROM migration_recovery_order_context c
		LEFT JOIN orders o ON o.order_id = c.order_id
		LEFT JOIN users buyer ON buyer.user_id = COALESCE(o.buyer_id, c.buyer_id)
		LEFT JOIN users seller ON seller.user_id = COALESCE(o.seller_user_id, c.seller_user_id)
		WHERE c.order_id = $1
		UNION ALL
		SELECT o.gig_id, o.buyer_id, o.seller_user_id, o.status,
		       COALESCE(buyer.username, ''), COALESCE(seller.username, '')
		FROM orders o
		LEFT JOIN users buyer ON buyer.user_id = o.buyer_id
		LEFT JOIN users seller ON seller.user_id = o.seller_user_id
		WHERE o.order_id = $1
		  AND NOT EXISTS (SELECT 1 FROM migration_recovery_order_context WHERE order_id = o.order_id)
		LIMIT 1`, legacyOrderID)
	rec.OrderID = orderID
	return rec, err
}

// Create inserts a review through the HTTP write repository.
func (r *ReviewRepository) Create(ctx context.Context, rec ReviewRecord) error {
	_, err := r.store.ExecContext(ctx, `INSERT INTO reviews (review_id,order_id,gig_id,buyer_id,seller_user_id,content,rating,buyer_username,seller_username,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, rec.ReviewID, rec.OrderID, rec.GigID, rec.BuyerID, rec.SellerUserID, rec.Content, rec.Rating, rec.BuyerUsername, rec.SellerUsername, rec.CreatedAt)
	return err
}

// Upsert projects one canonical review event.
func (r *ReviewRepository) Upsert(ctx context.Context, rec ReviewRecord) error {
	return upsertReview(ctx, r.store, rec)
}

func upsertReview(ctx context.Context, exec SQLExecutor, rec ReviewRecord) error {
	_, err := exec.ExecContext(ctx, `INSERT INTO reviews (review_id,order_id,gig_id,buyer_id,seller_user_id,content,rating,buyer_username,seller_username,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (review_id) DO UPDATE SET content=EXCLUDED.content,rating=EXCLUDED.rating,buyer_username=EXCLUDED.buyer_username,seller_username=EXCLUDED.seller_username`, rec.ReviewID, rec.OrderID, rec.GigID, rec.BuyerID, rec.SellerUserID, rec.Content, rec.Rating, rec.BuyerUsername, rec.SellerUsername, rec.CreatedAt)
	return err
}

// UpsertWithExecutor projects a review inside the consumer transaction.
func (r *ReviewRepository) UpsertWithExecutor(ctx context.Context, exec SQLExecutor, rec ReviewRecord) error {
	return upsertReview(ctx, exec, rec)
}

// RekeyProjectionID moves a review row when fallback recovery replaces its
// provisional migration identity with the reserved legacy ID. If the fallback
// path already wrote the reserved row, the provisional duplicate is removed.
func (r *ReviewRepository) RekeyProjectionID(ctx context.Context, exec SQLExecutor, provisionalID, reservedID int64) error {
	if exec == nil {
		return fmt.Errorf("review projection executor is nil")
	}
	if provisionalID <= 0 || reservedID <= 0 {
		return fmt.Errorf("review projection IDs must be positive")
	}
	if provisionalID == reservedID {
		return nil
	}
	_, err := exec.ExecContext(ctx, `WITH moved AS (
		UPDATE reviews
		SET review_id = $1
		WHERE review_id = $2
		  AND NOT EXISTS (SELECT 1 FROM reviews WHERE review_id = $1)
		RETURNING review_id
	)
	DELETE FROM reviews
	WHERE review_id = $2
	  AND EXISTS (SELECT 1 FROM reviews WHERE review_id = $1)`, reservedID, provisionalID)
	if err != nil {
		return fmt.Errorf("rekey fallback review projection: %w", err)
	}
	return nil
}

// DeleteWithExecutor removes a deactivated review projection.
func (r *ReviewRepository) DeleteWithExecutor(ctx context.Context, exec SQLExecutor, reviewID string) error {
	_, err := exec.ExecContext(ctx, `DELETE FROM reviews WHERE review_id=$1`, reviewID)
	return err
}
