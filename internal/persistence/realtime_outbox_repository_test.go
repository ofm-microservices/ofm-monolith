package persistence

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestRealtimeOutboxRepositoryEnqueuesInsideBoundTransaction(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sql mock: %v", err)
	}
	defer db.Close()
	mock.ExpectBegin()
	tx, err := sqlx.NewDb(db, "sqlmock").BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("begin transaction: %v", err)
	}
	query := regexp.QuoteMeta(`INSERT INTO migration_realtime_outbox
		(event_id, aggregate_type, aggregate_id, event_type, operation, schema_version, payload)
		VALUES ($1, $2, $3, 'realtime.delivery', 'created', 1, $4::jsonb)`)
	mock.ExpectExec(query).WithArgs("event-uuid", "order", "order-uuid", []byte(`{"type":"order.completed"}`)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()
	if err := NewRealtimeOutboxRepository(tx).Enqueue(context.Background(), "event-uuid", "order-uuid", []byte(`{"type":"order.completed"}`)); err != nil {
		t.Fatalf("enqueue realtime outbox event: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback transaction: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}
