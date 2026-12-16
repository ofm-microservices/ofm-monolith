package persistence

import (
	"context"
	"fmt"
	"time"
)

// ChatRepository owns PostgreSQL message persistence for order-scoped chat.
type ChatRepository struct{ exec SQLExecutor }

// NewChatRepository constructs a chat repository over the shared store.
func NewChatRepository(exec SQLExecutor) *ChatRepository {
	if exec == nil {
		return nil
	}
	return &ChatRepository{exec: exec}
}

// ChatMessageRecord is the storage-neutral message write model.
type ChatMessageRecord struct {
	OrderID, MessageID, SenderUserID, MessageType, Ciphertext, AttachmentsJSON string
	CreatedAt, UpdatedAt                                                       time.Time
	HasText, Deleted, Edited                                                   bool
}

// ChatRecord is the storage-neutral order chat aggregate write model.
type ChatRecord struct{ OrderID, BuyerID, SellerID, Status, CloseReason, LastMessageAt string }

// Participants loads the already-projected chat participants for a message
// event whose CDC payload contains only the order and sender fields.
func (r *ChatRepository) Participants(ctx context.Context, orderID string) (string, string, error) {
	queryer, ok := r.exec.(interface {
		GetContext(context.Context, any, string, ...any) error
	})
	if !ok {
		return "", "", fmt.Errorf("chat repository executor cannot query participants")
	}
	var participants struct {
		BuyerID  string `db:"buyer_id"`
		SellerID string `db:"seller_id"`
	}
	// Message CDC can race the chat aggregate projection because they originate
	// from separate committed rows. The order projection already owns the same
	// participant pair, so use it to materialize the chat context when the chat
	// row has not reached the monolith yet.
	if err := queryer.GetContext(ctx, &participants, `
		SELECT buyer_id,seller_id FROM chats_by_order WHERE order_id=$1
		UNION ALL
		SELECT buyer_id,seller_user_id AS seller_id FROM orders WHERE order_id=$1
		LIMIT 1`, orderID); err != nil {
		return "", "", err
	}
	return participants.BuyerID, participants.SellerID, nil
}

// EnsureChat creates the order chat when it does not already exist.
func (r *ChatRepository) EnsureChat(ctx context.Context, orderID, buyerID, sellerID, status string) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO chats_by_order (order_id,buyer_id,seller_id,status,close_reason,last_message_at,created_at,updated_at) VALUES ($1,$2,$3,$4,'',now(),now(),now()) ON CONFLICT (order_id) DO NOTHING`, orderID, buyerID, sellerID, status)
	return err
}

// CloseChat changes the lifecycle state of an order chat.
func (r *ChatRepository) CloseChat(ctx context.Context, orderID, status, reason string) error {
	_, err := r.exec.ExecContext(ctx, `UPDATE chats_by_order SET status=$2,close_reason=$3,updated_at=now() WHERE order_id=$1`, orderID, status, reason)
	return err
}

// TouchChat records the timestamp of the latest message.
func (r *ChatRepository) TouchChat(ctx context.Context, orderID string, at time.Time) error {
	_, err := r.exec.ExecContext(ctx, `UPDATE chats_by_order SET last_message_at=$2,updated_at=now() WHERE order_id=$1`, orderID, at.UTC())
	return err
}

// EnsureChatWithExecutor creates a chat using the caller's transaction.
func EnsureChatWithExecutor(ctx context.Context, exec SQLExecutor, orderID, buyerID, sellerID, status string) error {
	_, err := exec.ExecContext(ctx, `INSERT INTO chats_by_order (order_id,buyer_id,seller_id,status,close_reason,last_message_at,created_at,updated_at) VALUES ($1,$2,$3,$4,'',now(),now(),now()) ON CONFLICT (order_id) DO NOTHING`, orderID, buyerID, sellerID, status)
	return err
}

// CloseChatWithExecutor closes a chat using the caller's transaction.
func CloseChatWithExecutor(ctx context.Context, exec SQLExecutor, orderID, status, reason string) error {
	_, err := exec.ExecContext(ctx, `UPDATE chats_by_order SET status=$2,close_reason=$3,updated_at=now() WHERE order_id=$1`, orderID, status, reason)
	return err
}

// UpsertChat projects the chat aggregate into PostgreSQL.
func (r *ChatRepository) UpsertChat(ctx context.Context, rec ChatRecord) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO chats_by_order (order_id,buyer_id,seller_id,status,close_reason,last_message_at,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,COALESCE(NULLIF($6,'')::timestamptz,now()),now(),now()) ON CONFLICT (order_id) DO UPDATE SET buyer_id=EXCLUDED.buyer_id,seller_id=EXCLUDED.seller_id,status=EXCLUDED.status,close_reason=EXCLUDED.close_reason,last_message_at=EXCLUDED.last_message_at,updated_at=now()`, rec.OrderID, rec.BuyerID, rec.SellerID, rec.Status, rec.CloseReason, rec.LastMessageAt)
	return err
}

// CreateMessage writes both chat read tables and advances last_message_at.
func (r *ChatRepository) CreateMessage(ctx context.Context, rec ChatMessageRecord) error {
	if _, err := r.exec.ExecContext(ctx, `INSERT INTO chat_messages_by_order (order_id,created_at,message_id,sender_user_id,message_type,ciphertext,has_text,deleted,edited,attachments_json,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT (order_id,message_id) DO NOTHING`, rec.OrderID, rec.CreatedAt, rec.MessageID, rec.SenderUserID, rec.MessageType, rec.Ciphertext, rec.HasText, rec.Deleted, rec.Edited, rec.AttachmentsJSON, rec.UpdatedAt); err != nil {
		return err
	}
	if _, err := r.exec.ExecContext(ctx, `INSERT INTO chat_messages_by_id (order_id,message_id,sender_user_id,message_type,ciphertext,has_text,deleted,edited,attachments_json,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT (message_id) DO NOTHING`, rec.OrderID, rec.MessageID, rec.SenderUserID, rec.MessageType, rec.Ciphertext, rec.HasText, rec.Deleted, rec.Edited, rec.AttachmentsJSON, rec.CreatedAt, rec.UpdatedAt); err != nil {
		return err
	}
	_, err := r.exec.ExecContext(ctx, `UPDATE chats_by_order SET last_message_at=$1,updated_at=now() WHERE order_id=$2`, rec.CreatedAt, rec.OrderID)
	return err
}

// EditMessage updates both chat read tables consistently.
func (r *ChatRepository) EditMessage(ctx context.Context, rec ChatMessageRecord) error {
	if _, err := r.exec.ExecContext(ctx, `UPDATE chat_messages_by_id SET ciphertext=$1,has_text=true,edited=true,updated_at=$2 WHERE order_id=$3 AND message_id=$4`, rec.Ciphertext, rec.UpdatedAt, rec.OrderID, rec.MessageID); err != nil {
		return err
	}
	_, err := r.exec.ExecContext(ctx, `UPDATE chat_messages_by_order SET ciphertext=$1,has_text=true,edited=true,updated_at=$2 WHERE order_id=$3 AND created_at=$4 AND message_id=$5`, rec.Ciphertext, rec.UpdatedAt, rec.OrderID, rec.CreatedAt, rec.MessageID)
	return err
}

// DeleteMessage marks both chat read tables deleted.
func (r *ChatRepository) DeleteMessage(ctx context.Context, rec ChatMessageRecord) error {
	if _, err := r.exec.ExecContext(ctx, `UPDATE chat_messages_by_id SET deleted=true,updated_at=$1 WHERE order_id=$2 AND message_id=$3`, rec.UpdatedAt, rec.OrderID, rec.MessageID); err != nil {
		return err
	}
	_, err := r.exec.ExecContext(ctx, `UPDATE chat_messages_by_order SET deleted=true,updated_at=$1 WHERE order_id=$2 AND created_at=$3 AND message_id=$4`, rec.UpdatedAt, rec.OrderID, rec.CreatedAt, rec.MessageID)
	return err
}

// DeleteChat removes all PostgreSQL chat projections for an order.
func (r *ChatRepository) DeleteChat(ctx context.Context, orderID string) error {
	if _, err := r.exec.ExecContext(ctx, `DELETE FROM chat_messages_by_order WHERE order_id=$1`, orderID); err != nil {
		return err
	}
	if _, err := r.exec.ExecContext(ctx, `DELETE FROM chat_messages_by_id WHERE order_id=$1`, orderID); err != nil {
		return err
	}
	_, err := r.exec.ExecContext(ctx, `DELETE FROM chats_by_order WHERE order_id=$1`, orderID)
	return err
}
