package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
)

// MigrationRepository owns idempotency markers and fallback payload storage
// used by the inbound Kafka projection transaction.
type MigrationRepository struct{ exec SQLExecutor }

// NewMigrationRepository constructs a migration repository over a transaction.
func NewMigrationRepository(exec SQLExecutor) *MigrationRepository {
	if exec == nil {
		return nil
	}
	return &MigrationRepository{exec: exec}
}

// ClaimEvent atomically claims an event and reports whether it was new.
func (r *MigrationRepository) ClaimEvent(ctx context.Context, eventID, eventType, sourceService, aggregateType, aggregateID string, version int64) (bool, error) {
	result, err := r.exec.ExecContext(ctx, `INSERT INTO processed_events (event_id,event_type,source_service,aggregate_type,aggregate_id,aggregate_version) VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (event_id) DO NOTHING`, eventID, eventType, sourceService, aggregateType, aggregateID, version)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// ReleaseEventClaim removes a claim when an event is durably deferred for a
// missing dependency, allowing the retry worker to claim it later.
func (r *MigrationRepository) ReleaseEventClaim(ctx context.Context, eventID string) error {
	if r == nil || r.exec == nil {
		return fmt.Errorf("migration repository is nil")
	}
	_, err := r.exec.ExecContext(ctx, `DELETE FROM processed_events WHERE event_id=$1`, eventID)
	return err
}

// StoreFallback preserves a canonical event whose relational payload is
// incomplete or intentionally unmapped.
func (r *MigrationRepository) StoreFallback(ctx context.Context, eventID, eventType, sourceService, aggregateType, aggregateID string, version int64, payload []byte, occurredAt time.Time) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO migration_event_payloads (event_id,event_type,source_service,aggregate_type,aggregate_id,aggregate_version,payload,occurred_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (event_id) DO NOTHING`, eventID, eventType, sourceService, aggregateType, aggregateID, version, payload, occurredAt)
	return err
}

// FallbackOperation is the durable state of a write accepted while its owning
// gRPC service was unavailable. It deliberately stores a command payload, not
// a copy of the microservice's database model.
type FallbackOperation struct {
	CommandID      string
	CorrelationID  string
	IdempotencyKey string
	AggregateType  string
	Operation      string
	LegacyID       *int64
	UUIDID         *string
	Status         string
	Payload        []byte
}

// PrepareFallback durably records a recovery intent before the monolith route
// executes. Numeric identity reservation is performed by the Store before this
// method so the reserved value can be attached to the request metadata.
func (r *MigrationRepository) PrepareFallback(ctx context.Context, op FallbackOperation) error {
	if r == nil || r.exec == nil {
		return fmt.Errorf("migration repository is nil")
	}
	_, err := r.exec.ExecContext(ctx, `INSERT INTO migration_fallback_operations
		(command_id,correlation_id,idempotency_key,aggregate_type,operation,legacy_id,uuid_id,status,payload)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'capturing',$8)
		ON CONFLICT (idempotency_key) DO NOTHING`, op.CommandID, op.CorrelationID, op.IdempotencyKey,
		op.AggregateType, op.Operation, op.LegacyID, op.UUIDID, op.Payload)
	if err != nil {
		return fmt.Errorf("prepare fallback operation: %w", err)
	}
	return nil
}

// EnqueueFallback atomically records a fallback operation and its Kafka
// envelope. Callers must invoke it inside the same transaction as the local
// numeric write.
func (r *MigrationRepository) EnqueueFallback(ctx context.Context, op FallbackOperation, envelope events.Envelope, topic, key string) error {
	if r == nil || r.exec == nil {
		return fmt.Errorf("migration repository is nil")
	}
	body, err := json.Marshal(envelope)
	if err != nil {
		return fmt.Errorf("marshal fallback envelope: %w", err)
	}
	if len(op.Payload) == 0 {
		op.Payload = envelope.Payload
	}
	_, err = r.exec.ExecContext(ctx, `INSERT INTO migration_fallback_operations
		(command_id,correlation_id,idempotency_key,aggregate_type,operation,legacy_id,uuid_id,status,payload)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (idempotency_key) DO UPDATE SET correlation_id=EXCLUDED.correlation_id, aggregate_type=EXCLUDED.aggregate_type, operation=EXCLUDED.operation, legacy_id=COALESCE(EXCLUDED.legacy_id,migration_fallback_operations.legacy_id), payload=EXCLUDED.payload, status='pending', updated_at=NOW()`, op.CommandID, op.CorrelationID, op.IdempotencyKey,
		op.AggregateType, op.Operation, op.LegacyID, op.UUIDID, "pending", op.Payload)
	if err != nil {
		return fmt.Errorf("store fallback operation: %w", err)
	}
	_, err = r.exec.ExecContext(ctx, `INSERT INTO migration_fallback_outbox
		(command_id,topic,key,envelope) VALUES ($1,$2,$3,$4)
		ON CONFLICT (command_id) DO NOTHING`, op.CommandID, topic, key, body)
	if err != nil {
		return fmt.Errorf("store fallback outbox: %w", err)
	}
	return nil
}
