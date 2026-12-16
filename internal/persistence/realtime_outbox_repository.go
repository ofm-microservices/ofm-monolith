package persistence

import (
	"context"
	"fmt"

	"github.com/jmoiron/sqlx"
)

// RealtimeOutboxRepository persists client notifications beside the monolith
// state transition that produced them, for Debezium delivery to realtime.
type RealtimeOutboxRepository struct {
	tx *sqlx.Tx
}

// NewRealtimeOutboxRepository binds the notification writer to a business
// transaction so state and its realtime event commit atomically.
func NewRealtimeOutboxRepository(tx *sqlx.Tx) *RealtimeOutboxRepository {
	if tx == nil {
		return nil
	}
	return &RealtimeOutboxRepository{tx: tx}
}

// Enqueue stores one client-facing event in the transaction's CDC outbox.
func (r *RealtimeOutboxRepository) Enqueue(ctx context.Context, eventID, aggregateID string, payload []byte) error {
	return r.EnqueueAggregate(ctx, eventID, "order", aggregateID, payload)
}

// EnqueueAggregate stores a client event using its owning business aggregate.
// Registration events use the session as the aggregate so realtime-service
// can replay them to WebSocket clients that connect after publication.
func (r *RealtimeOutboxRepository) EnqueueAggregate(ctx context.Context, eventID, aggregateType, aggregateID string, payload []byte) error {
	if r == nil || r.tx == nil {
		return fmt.Errorf("realtime outbox transaction is nil")
	}
	_, err := r.tx.ExecContext(ctx, `INSERT INTO migration_realtime_outbox
		(event_id, aggregate_type, aggregate_id, event_type, operation, schema_version, payload)
		VALUES ($1, $2, $3, 'realtime.delivery', 'created', 1, $4::jsonb)`, eventID, aggregateType, aggregateID, payload)
	if err != nil {
		return fmt.Errorf("insert realtime outbox event: %w", err)
	}
	return nil
}
