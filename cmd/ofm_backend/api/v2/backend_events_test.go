package v2

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"ofm_backend/internal/persistence"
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
	if err := (&Handler{}).enqueueRealtimeRegistrationEvent(ctx, tx, "63738065", "registration.code_sent", "accepted"); err != nil {
		t.Fatalf("enqueueRealtimeRegistrationEvent: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}

func TestEnqueueRealtimeChatCreatedForFallbackOrder(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sqlDB := sqlx.NewDb(db, "sqlmock")
	store := persistence.New(sqlDB)
	handler := NewHandlerWithStore(store, nil, nil, nil)
	ctx := context.Background()
	orderID := "01900000-0000-7000-8000-000000000010"
	buyerID := "01900000-0000-7000-8000-000000000011"
	sellerID := "01900000-0000-7000-8000-000000000012"

	mock.ExpectBegin()
	tx, err := sqlDB.BeginTxx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	query := regexp.QuoteMeta(`INSERT INTO migration_realtime_outbox
		(event_id, aggregate_type, aggregate_id, event_type, operation, schema_version, payload)
		VALUES ($1, $2, $3, 'realtime.delivery', 'created', 1, $4::jsonb)`)
	for _, userID := range []string{buyerID, sellerID} {
		mock.ExpectExec(query).WithArgs(sqlmock.AnyArg(), "chat", orderID, realtimeChatPayloadMatcher{userID: userID, orderID: orderID, runID: "run-123"}).WillReturnResult(sqlmock.NewResult(0, 1))
	}
	mock.ExpectRollback()
	if err := handler.enqueueRealtimeChatCreated(ctx, tx, orderID, buyerID, sellerID, "run-123"); err != nil {
		t.Fatalf("enqueue chat-created notifications: %v", err)
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

type realtimeChatPayloadMatcher struct {
	userID  string
	orderID string
	runID   string
}

func (m realtimeChatPayloadMatcher) Match(value driver.Value) bool {
	var delivery struct {
		EventID       string `json:"event_id"`
		AggregateType string `json:"aggregate_type"`
		AggregateID   string `json:"aggregate_id"`
		TestRunID     string `json:"test_run_id"`
		UserID        string `json:"user_id"`
		DeliveryScope string `json:"delivery_scope"`
		Type          string `json:"type"`
		Payload       struct {
			OrderID string `json:"order_id"`
		} `json:"payload"`
	}
	raw, ok := value.([]byte)
	if !ok || json.Unmarshal(raw, &delivery) != nil {
		return false
	}
	return delivery.EventID != "" && delivery.AggregateType == "chat" && delivery.AggregateID == m.orderID && delivery.TestRunID == m.runID && delivery.UserID == m.userID && delivery.DeliveryScope == "user" && delivery.Type == "chat.created" && delivery.Payload.OrderID == m.orderID
}
