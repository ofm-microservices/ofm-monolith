package persistence

import (
	"context"
	"fmt"
	"time"

	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
)

// PendingProjection records an event whose dependencies have not arrived yet.
type PendingProjection struct {
	Event             events.Envelope
	MissingDependency string
	Attempts          int
	NextAttemptAt     time.Time
	LastError         string
}

// PendingProjectionRecord is the database representation used by the retry worker.
type PendingProjectionRecord struct {
	EventID          string    `db:"event_id"`
	CommandID        string    `db:"command_id"`
	CorrelationID    string    `db:"correlation_id"`
	CausationID      string    `db:"causation_id"`
	IdempotencyKey   string    `db:"idempotency_key"`
	EventType        string    `db:"event_type"`
	Operation        string    `db:"operation"`
	SchemaVersion    int       `db:"schema_version"`
	SourceService    string    `db:"source_service"`
	AggregateType    string    `db:"aggregate_type"`
	AggregateID      string    `db:"aggregate_id"`
	AggregateVersion int64     `db:"aggregate_version"`
	Payload          []byte    `db:"payload"`
	Attempts         int       `db:"attempts"`
	NextAttemptAt    time.Time `db:"next_attempt_at"`
	OccurredAt       time.Time `db:"occurred_at"`
}

// StorePendingProjection persists a dependency-blocked event in the same
// transaction as its idempotency claim, allowing the Kafka offset to advance.
func (r *MigrationRepository) StorePendingProjection(ctx context.Context, p PendingProjection) error {
	if r == nil || r.exec == nil {
		return fmt.Errorf("pending projection repository is nil")
	}
	_, err := r.exec.ExecContext(ctx, `
		INSERT INTO migration_pending_projections
		(event_id,command_id,correlation_id,causation_id,idempotency_key,event_type,operation,schema_version,source_service,aggregate_type,aggregate_id,aggregate_version,payload,missing_dependency,attempts,next_attempt_at,last_error,occurred_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		ON CONFLICT (event_id) DO UPDATE SET attempts=EXCLUDED.attempts,
		 next_attempt_at=EXCLUDED.next_attempt_at,last_error=EXCLUDED.last_error,updated_at=NOW()`,
		p.Event.EventID, p.Event.CommandID, p.Event.CorrelationID, p.Event.CausationID, p.Event.IdempotencyKey,
		p.Event.EventType, p.Event.Operation, p.Event.SchemaVersion, p.Event.SourceService, p.Event.AggregateType,
		p.Event.AggregateID, p.Event.AggregateVersion, p.Event.Payload, p.MissingDependency,
		p.Attempts, p.NextAttemptAt, p.LastError, p.Event.OccurredAt)
	return err
}

// ListDuePendingProjections returns dependency-blocked events ready for replay.
func (s *Store) ListDuePendingProjections(ctx context.Context, limit int) ([]PendingProjectionRecord, error) {
	if s == nil || s.db == nil {
		return nil, fmt.Errorf("persistence store is nil")
	}
	if limit <= 0 || limit > 1000 {
		limit = 100
	}
	var rows []PendingProjectionRecord
	err := s.db.SelectContext(ctx, &rows, `SELECT event_id,command_id,correlation_id,causation_id,idempotency_key,event_type,operation,schema_version,source_service,aggregate_type,aggregate_id,aggregate_version,payload,attempts,next_attempt_at,occurred_at FROM migration_pending_projections WHERE next_attempt_at <= NOW() ORDER BY next_attempt_at LIMIT $1`, limit)
	return rows, err
}

// DeletePendingProjection removes a pending event after successful replay.
func (s *Store) DeletePendingProjection(ctx context.Context, eventID string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("persistence store is nil")
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM migration_pending_projections WHERE event_id=$1`, eventID)
	return err
}

// ReschedulePendingProjection applies bounded exponential backoff to a pending event.
func (s *Store) ReschedulePendingProjection(ctx context.Context, eventID string, attempts int, next time.Time, lastError string) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("persistence store is nil")
	}
	_, err := s.db.ExecContext(ctx, `UPDATE migration_pending_projections SET attempts=$2,next_attempt_at=$3,last_error=$4,updated_at=NOW() WHERE event_id=$1`, eventID, attempts, next, lastError)
	return err
}
