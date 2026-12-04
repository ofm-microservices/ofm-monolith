package v2

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
)

type registrationDeliveryMatcher struct {
	wantSessionID string
}

func (m registrationDeliveryMatcher) Match(value driver.Value) bool {
	raw, ok := value.([]byte)
	if !ok {
		if text, stringOK := value.(string); stringOK {
			raw = []byte(text)
		} else {
			return false
		}
	}
	var delivery realtimeRegistrationDelivery
	if err := json.Unmarshal(raw, &delivery); err != nil {
		return false
	}
	var payload map[string]string
	if err := json.Unmarshal(delivery.Payload, &payload); err != nil {
		return false
	}
	return delivery.AggregateID == m.wantSessionID && delivery.OperationID == m.wantSessionID && payload["session_id"] == m.wantSessionID
}

func TestEnqueueRealtimeRegistrationEventUsesCanonicalFallbackSessionID(t *testing.T) {
	const want = "01900000-0000-7000-8000-000000000001"
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()
	mock.ExpectBegin()
	tx, err := sqlx.NewDb(db, "sqlmock").BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTxx: %v", err)
	}
	mock.ExpectExec("INSERT INTO migration_realtime_outbox").
		WithArgs(sqlmock.AnyArg(), "registration", want, registrationDeliveryMatcher{wantSessionID: want}).
		WillReturnResult(sqlmock.NewResult(1, 1))
	mock.ExpectRollback()

	ctx := context.WithValue(context.Background(), "ofm.fallback.metadata", &events.FallbackMetadata{
		ReservedUUIDs: map[string]string{"signup_session": want},
	})
	handler := &Handler{}
	if err := handler.enqueueRealtimeRegistrationEvent(ctx, tx, "63738065", "registration.code_sent", "accepted"); err != nil {
		t.Fatalf("enqueueRealtimeRegistrationEvent: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}
