package persistence

import (
	"context"
	"fmt"
	"time"
)

// MigrationFailure is a durable terminal projection failure awaiting external
// DLQ publication. The monolith stores it but does not publish Kafka events.
type MigrationFailure struct {
	ID                int64     `db:"id"`
	OriginalTopic     string    `db:"original_topic"`
	OriginalPartition int       `db:"original_partition"`
	OriginalOffset    int64     `db:"original_offset"`
	OriginalKey       []byte    `db:"original_key"`
	OriginalValue     []byte    `db:"original_value"`
	Attempts          int       `db:"attempts"`
	ErrorClass        string    `db:"error_class"`
	ErrorMessage      string    `db:"error_message"`
	FailedAt          time.Time `db:"failed_at"`
}

// RecordMigrationFailure durably records a bounded terminal projection error.
func (s *Store) RecordMigrationFailure(ctx context.Context, failure MigrationFailure) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("persistence store is nil")
	}
	_, err := s.ExecContext(ctx, `INSERT INTO migration_projection_failures
 (original_topic, original_partition, original_offset, original_key, original_value, attempts, error_class, error_message, failed_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (original_topic, original_partition, original_offset) DO NOTHING`,
		failure.OriginalTopic, failure.OriginalPartition, failure.OriginalOffset, failure.OriginalKey, failure.OriginalValue, failure.Attempts, failure.ErrorClass, failure.ErrorMessage, failure.FailedAt)
	return err
}
