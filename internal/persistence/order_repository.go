package persistence

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// OrderRepository owns order write transitions shared by v2 HTTP and Kafka
// projection paths.
type OrderRepository struct{ exec SQLExecutor }

// NewOrderRepository constructs an order repository over a Store or tx.
func NewOrderRepository(exec SQLExecutor) *OrderRepository {
	if exec == nil {
		return nil
	}
	return &OrderRepository{exec: exec}
}

// OrderRecord contains the canonical fields needed for an order upsert.
type OrderRecord struct {
	OrderID, SagaID, BuyerID, SellerUserID, SellerUsername, GigID, PackageID, Status, IdempotencyKey              string
	PaymentIntentID, PaymentReleaseID, FailureReason, DeliveredAt, CompletedAt, DisputedAt, BuyerResponseDeadline string
	RevisionCountUsed                                                                                             int32
	UpdatedAt                                                                                                     time.Time
}

// OrderSnapshotRecord is the immutable gig/package view captured when an
// order starts. It is shared by the HTTP order flow and projection callers.
type OrderSnapshotRecord struct {
	OrderID, GigID, GigTitle, PackageID, PackageTier, PackageDescription string
	PackageDeliveryDays                                                  int32
	PriceCents                                                           int64
	Currency, SellerUsername, PictureFileID                              string
	Questions                                                            []OrderQuestionSnapshotRecord
}

// OrderQuestionSnapshotRecord is one requirement question captured with an order.
type OrderQuestionSnapshotRecord struct {
	QuestionID, Text, Type string
	Required               bool
	OptionsJSON            string
	SortOrder              int32
}

// UpsertQuestionSnapshot projects one order requirement question from CDC.
func (r *OrderRepository) UpsertQuestionSnapshot(ctx context.Context, orderID, questionID, text, questionType string, required bool, optionsJSON string, sortOrder int32, createdAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_question_snapshots (order_id,question_id,text,type,required,options_json,sort_order,created_at) VALUES ($1::BIGINT,$2::BIGINT,$3,$4,$5,$6,$7,$8) ON CONFLICT (order_id,question_id) DO UPDATE SET text=EXCLUDED.text,type=EXCLUDED.type,required=EXCLUDED.required,options_json=EXCLUDED.options_json,sort_order=EXCLUDED.sort_order`, orderID, questionID, text, questionType, required, optionsJSON, sortOrder, createdAt)
	return err
}

// DeliveryRecord contains seller delivery data for one order transition.
type DeliveryRecord struct {
	OrderID, SellerID, Message string
	AttachmentIDs              []string
}

// UpsertRequirementAnswer projects one order requirement answer from CDC.
func (r *OrderRepository) UpsertRequirementAnswer(ctx context.Context, orderID, questionID, value string, createdAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_requirement_answers (order_id,question_id,answer_value,created_at) VALUES ($1::BIGINT,$2::BIGINT,$3,$4) ON CONFLICT (order_id,question_id) DO UPDATE SET answer_value=EXCLUDED.answer_value`, orderID, questionID, value, createdAt)
	return err
}

// UpsertBuyerMessage projects the latest buyer message from CDC.
func (r *OrderRepository) UpsertBuyerMessage(ctx context.Context, orderID, message string, createdAt, updatedAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_buyer_messages (order_id,message,created_at,updated_at) VALUES ($1::BIGINT,$2,$3,$4) ON CONFLICT (order_id) DO UPDATE SET message=EXCLUDED.message,updated_at=EXCLUDED.updated_at`, orderID, message, createdAt, updatedAt)
	return err
}

// UpsertDeliveryProjection projects a delivery row from CDC.
func (r *OrderRepository) UpsertDeliveryProjection(ctx context.Context, orderID, sellerID, message string, createdAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_deliveries (order_id,seller_id,delivery_message,created_at) VALUES ($1::BIGINT,$2::BIGINT,$3,$4) ON CONFLICT (order_id) DO UPDATE SET seller_id=EXCLUDED.seller_id,delivery_message=EXCLUDED.delivery_message,created_at=EXCLUDED.created_at`, orderID, sellerID, message, createdAt)
	return err
}

// UpsertDeliveryFile projects one delivery file from CDC.
func (r *OrderRepository) UpsertDeliveryFile(ctx context.Context, orderID, fileID string, sortOrder int32, createdAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_delivery_files (order_id,file_id,sort_order,created_at) VALUES ($1::BIGINT,$2::BIGINT,$3,$4) ON CONFLICT (order_id,file_id) DO UPDATE SET sort_order=EXCLUDED.sort_order`, orderID, fileID, sortOrder, createdAt)
	return err
}

// UpsertAttachment projects one order attachment from CDC.
func (r *OrderRepository) UpsertAttachment(ctx context.Context, orderID, attachmentID, fileID string, sortOrder int32, createdAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_attachments (order_id,attachment_id,file_id,sort_order,created_at) VALUES ($1::BIGINT,$2::BIGINT,$3::BIGINT,$4,$5) ON CONFLICT (order_id,attachment_id) DO UPDATE SET file_id=EXCLUDED.file_id,sort_order=EXCLUDED.sort_order`, orderID, attachmentID, fileID, sortOrder, createdAt)
	return err
}

// UpsertDisputeProjection projects an order dispute row from CDC.
func (r *OrderRepository) UpsertDisputeProjection(ctx context.Context, orderID, buyerID, reason, initiatorID, initiatorRole, disputeType string, createdAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_disputes (order_id,buyer_id,reason,initiator_user_id,initiator_role,dispute_type,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7) ON CONFLICT (order_id) DO UPDATE SET buyer_id=EXCLUDED.buyer_id,reason=EXCLUDED.reason,initiator_user_id=EXCLUDED.initiator_user_id,initiator_role=EXCLUDED.initiator_role,dispute_type=EXCLUDED.dispute_type`, orderID, buyerID, reason, initiatorID, initiatorRole, disputeType, createdAt)
	return err
}

// UpsertRevisionProjection projects a buyer revision request from order-service CDC.
func (r *OrderRepository) UpsertRevisionProjection(ctx context.Context, orderID, buyerID, reason string, createdAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_revision_requests (order_id,buyer_id,reason,created_at) VALUES ($1,$2,$3,$4) ON CONFLICT (order_id) DO UPDATE SET buyer_id=EXCLUDED.buyer_id,reason=EXCLUDED.reason,created_at=EXCLUDED.created_at`, orderID, buyerID, reason, createdAt)
	return err
}

// DeleteRequirementAnswer removes a deactivated answer projection.
func (r *OrderRepository) DeleteRequirementAnswer(ctx context.Context, orderID, questionID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM order_requirement_answers WHERE order_id=$1 AND question_id=$2`, orderID, questionID)
	return err
}

// DeleteDeliveryFile removes a deactivated delivery-file projection.
func (r *OrderRepository) DeleteDeliveryFile(ctx context.Context, orderID, fileID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM order_delivery_files WHERE order_id=$1 AND file_id=$2`, orderID, fileID)
	return err
}

// DeleteAttachment removes a deactivated order-attachment projection.
func (r *OrderRepository) DeleteAttachment(ctx context.Context, orderID, attachmentID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM order_attachments WHERE order_id=$1 AND attachment_id=$2`, orderID, attachmentID)
	return err
}

// Create inserts an order in the initial requirements state.
func (r *OrderRepository) Create(ctx context.Context, tx *sqlx.Tx, rec OrderRecord, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO orders (order_id,saga_id,buyer_id,seller_user_id,gig_id,package_id,status,idempotency_key,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,'requirements_pending',$7,$8,$8)`, rec.OrderID, rec.SagaID, rec.BuyerID, rec.SellerUserID, rec.GigID, rec.PackageID, rec.IdempotencyKey, now)
	return err
}

// CreateSnapshot persists the gig/package and requirement-question snapshot
// in the same transaction as the order row.
func (r *OrderRepository) CreateSnapshot(ctx context.Context, tx *sqlx.Tx, rec OrderSnapshotRecord, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO order_gig_snapshot (order_id,gig_id,gig_title,package_id,package_tier,package_description,package_delivery_days,price_cents,currency,seller_username,picture_file_id,created_at) VALUES ($1::BIGINT,$2::BIGINT,$3,$4::BIGINT,$5,$6,$7,$8,$9,$10,CASE WHEN $11::TEXT ~ '^[0-9]+$' AND EXISTS (SELECT 1 FROM files WHERE file_id=$11::BIGINT) THEN $11::BIGINT ELSE NULL END,$12) ON CONFLICT (order_id) DO UPDATE SET gig_id=EXCLUDED.gig_id,gig_title=EXCLUDED.gig_title,package_id=EXCLUDED.package_id,package_tier=EXCLUDED.package_tier,package_description=EXCLUDED.package_description,package_delivery_days=EXCLUDED.package_delivery_days,price_cents=EXCLUDED.price_cents,currency=EXCLUDED.currency,seller_username=EXCLUDED.seller_username,picture_file_id=EXCLUDED.picture_file_id`, rec.OrderID, rec.GigID, rec.GigTitle, rec.PackageID, rec.PackageTier, rec.PackageDescription, rec.PackageDeliveryDays, rec.PriceCents, rec.Currency, rec.SellerUsername, rec.PictureFileID, now)
	if err != nil {
		return err
	}
	for _, question := range rec.Questions {
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_question_snapshots (order_id,question_id,text,type,required,options_json,sort_order,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (order_id,question_id) DO UPDATE SET text=EXCLUDED.text,type=EXCLUDED.type,required=EXCLUDED.required,options_json=EXCLUDED.options_json,sort_order=EXCLUDED.sort_order`, rec.OrderID, question.QuestionID, question.Text, question.Type, question.Required, question.OptionsJSON, question.SortOrder, now); err != nil {
			return err
		}
	}
	return nil
}

// SubmitRequirements writes answers and advances the order atomically.
func (r *OrderRepository) SubmitRequirements(ctx context.Context, tx *sqlx.Tx, orderID string, answers []struct{ QuestionID, Value string }) error {
	for _, answer := range answers {
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_requirement_answers (order_id,question_id,answer_value,created_at) VALUES ($1,$2,$3,now()) ON CONFLICT (order_id,question_id) DO UPDATE SET answer_value=excluded.answer_value`, orderID, answer.QuestionID, answer.Value); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE orders SET status='requirements_completed',updated_at=now() WHERE order_id=$1`, orderID)
	return err
}

// SubmitMessage records the buyer message and advances the order.
func (r *OrderRepository) SubmitMessage(ctx context.Context, orderID, message string) error {
	if _, err := r.exec.ExecContext(ctx, `INSERT INTO order_buyer_messages (order_id,message,created_at,updated_at) VALUES ($1,$2,now(),now()) ON CONFLICT (order_id) DO UPDATE SET message=EXCLUDED.message,updated_at=now()`, orderID, message); err != nil {
		return err
	}
	_, err := r.exec.ExecContext(ctx, `UPDATE orders SET status='message_completed',updated_at=now() WHERE order_id=$1`, orderID)
	return err
}

// Deliver atomically stores a delivery and advances a confirmed order.
func (r *OrderRepository) Deliver(ctx context.Context, tx *sqlx.Tx, rec DeliveryRecord) error {
	var buyerID, sellerID, status string
	if err := tx.QueryRowContext(ctx, `SELECT buyer_id,seller_user_id,status FROM orders WHERE order_id=$1 FOR UPDATE`, rec.OrderID).Scan(&buyerID, &sellerID, &status); err != nil {
		return err
	}
	if sellerID != rec.SellerID || (status != "confirmed" && status != "revision_requested") {
		return fmt.Errorf("order is not ready for delivery")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO order_deliveries (order_id,seller_id,delivery_message,created_at) VALUES ($1,$2,$3,now()) ON CONFLICT (order_id) DO UPDATE SET seller_id=EXCLUDED.seller_id,delivery_message=EXCLUDED.delivery_message,created_at=now()`, rec.OrderID, rec.SellerID, rec.Message); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM order_delivery_files WHERE order_id=$1`, rec.OrderID); err != nil {
		return err
	}
	for idx, fileID := range rec.AttachmentIDs {
		if _, err := tx.ExecContext(ctx, `INSERT INTO order_delivery_files (order_id,file_id,sort_order,created_at) VALUES ($1,$2,$3,now())`, rec.OrderID, fileID, idx); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE orders SET status='delivered',delivered_at=now(),updated_at=now() WHERE order_id=$1`, rec.OrderID)
	return err
}

// Accept advances a delivered order to completed for its buyer.
func (r *OrderRepository) Accept(ctx context.Context, tx *sqlx.Tx, orderID, buyerID string) error {
	var status string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM orders WHERE order_id=$1 FOR UPDATE`, orderID).Scan(&status); err != nil {
		return err
	}
	if status != "delivered" {
		return fmt.Errorf("order is not ready for acceptance")
	}
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status='completed',completed_at=now(),updated_at=now() WHERE order_id=$1 AND buyer_id=$2 AND status='delivered'`, orderID, buyerID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("order is not owned by buyer")
	}
	return nil
}

// RequestRevision atomically records the revision request and advances order state.
func (r *OrderRepository) RequestRevision(ctx context.Context, tx *sqlx.Tx, orderID, buyerID, reason string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO order_revision_requests (order_id,buyer_id,reason,created_at) VALUES ($1,$2,$3,now()) ON CONFLICT (order_id) DO UPDATE SET buyer_id=EXCLUDED.buyer_id,reason=EXCLUDED.reason,created_at=now()`, orderID, buyerID, reason); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status='revision_requested',revision_count_used=COALESCE(revision_count_used,0)+1,updated_at=now() WHERE order_id=$1 AND buyer_id=$2 AND status='delivered'`, orderID, buyerID)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count != 1 {
		return fmt.Errorf("order is not ready for revision")
	}
	return nil
}

// OpenDispute records a participant dispute and advances a delivered order.
// The explicit dispute type and initiator fields mirror order-service writes.
func (r *OrderRepository) OpenDispute(ctx context.Context, tx *sqlx.Tx, orderID, initiatorID, disputeType, reason string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO order_disputes (order_id,buyer_id,reason,initiator_user_id,initiator_role,dispute_type,created_at) VALUES ($1,$2,$3,$2,'buyer',$4,now()) ON CONFLICT (order_id) DO UPDATE SET reason=EXCLUDED.reason,initiator_user_id=EXCLUDED.initiator_user_id,initiator_role=EXCLUDED.initiator_role,dispute_type=EXCLUDED.dispute_type`, orderID, initiatorID, reason, disputeType); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status='disputed',disputed_at=now(),updated_at=now() WHERE order_id=$1 AND buyer_id=$2 AND status='delivered'`, orderID, initiatorID)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil {
		return err
	} else if count != 1 {
		return fmt.Errorf("order is not ready for dispute")
	}
	return nil
}

// ResolveDispute closes a disputed order and records its payment release.
func (r *OrderRepository) ResolveDispute(ctx context.Context, tx *sqlx.Tx, orderID, paymentReleaseID string) error {
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status='dispute_resolved',payment_release_id=$2,completed_at=now(),updated_at=now() WHERE order_id=$1 AND status='disputed'`, orderID, paymentReleaseID)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fmt.Errorf("order is not ready for dispute resolution")
	}
	return nil
}

// Upsert projects a canonical order event into the monolith order table.
func (r *OrderRepository) Upsert(ctx context.Context, rec OrderRecord) error {
	if rec.UpdatedAt.IsZero() {
		rec.UpdatedAt = time.Now().UTC()
	}
	_, err := r.exec.ExecContext(ctx, `INSERT INTO orders (order_id,saga_id,buyer_id,seller_user_id,seller_username,gig_id,package_id,status,idempotency_key,payment_intent_id,payment_release_id,failure_reason,delivered_at,completed_at,disputed_at,buyer_response_deadline,revision_count_used,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,CAST(NULLIF(CAST($10 AS TEXT),'') AS BIGINT),CAST(NULLIF(CAST($11 AS TEXT),'') AS BIGINT),NULLIF($12,''),NULLIF($13,'')::timestamptz,NULLIF($14,'')::timestamptz,NULLIF($15,'')::timestamptz,NULLIF($16,'')::timestamptz,$17,now(),$18) ON CONFLICT (order_id) DO UPDATE SET seller_username=COALESCE(NULLIF(EXCLUDED.seller_username,''),orders.seller_username),status=CASE WHEN EXCLUDED.status='requirements_pending' AND orders.status<>'requirements_pending' THEN orders.status WHEN EXCLUDED.status='' THEN orders.status ELSE EXCLUDED.status END,payment_intent_id=EXCLUDED.payment_intent_id,payment_release_id=EXCLUDED.payment_release_id,failure_reason=EXCLUDED.failure_reason,delivered_at=COALESCE(EXCLUDED.delivered_at,orders.delivered_at),completed_at=COALESCE(EXCLUDED.completed_at,orders.completed_at),disputed_at=COALESCE(EXCLUDED.disputed_at,orders.disputed_at),buyer_response_deadline=COALESCE(EXCLUDED.buyer_response_deadline,orders.buyer_response_deadline),revision_count_used=EXCLUDED.revision_count_used,updated_at=EXCLUDED.updated_at WHERE EXCLUDED.updated_at >= orders.updated_at`, rec.OrderID, rec.SagaID, rec.BuyerID, rec.SellerUserID, rec.SellerUsername, rec.GigID, rec.PackageID, rec.Status, rec.IdempotencyKey, rec.PaymentIntentID, rec.PaymentReleaseID, rec.FailureReason, rec.DeliveredAt, rec.CompletedAt, rec.DisputedAt, rec.BuyerResponseDeadline, rec.RevisionCountUsed, rec.UpdatedAt)
	return err
}

// Delete removes an order and its compatibility projection by aggregate ID.
func (r *OrderRepository) Delete(ctx context.Context, orderID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM orders WHERE order_id=$1`, orderID)
	return err
}

var _ SQLExecutor = (*sqlx.DB)(nil)
var _ SQLExecutor = (*sqlx.Tx)(nil)
