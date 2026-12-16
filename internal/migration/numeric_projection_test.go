package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
)

func TestNormalizeProjectionIDsResolvesAllIdentitiesInStableOrder(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	tx, err := sqlx.NewDb(db, "sqlmock").Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	identities := []struct {
		entityType string
		uuid       string
		legacyID   int64
	}{
		{"gig", "01900000-0000-7000-8000-000000000002", 12},
		{"order", "01900000-0000-7000-8000-000000000001", 11},
		{"user", "01900000-0000-7000-8000-000000000003", 13},
	}
	for _, identity := range identities {
		lookup := regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid")
		mock.ExpectQuery(lookup).WithArgs(identity.entityType, identity.uuid).WillReturnError(sql.ErrNoRows)
		mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_xact_lock(hashtextextended($1, 0))")).
			WithArgs(identity.entityType + ":" + identity.uuid).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(lookup).WithArgs(identity.entityType, identity.uuid).WillReturnError(sql.ErrNoRows)
		mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_id_mapping")).
			WithArgs(identity.entityType, identity.uuid).WillReturnResult(sqlmock.NewResult(0, 1))
		mock.ExpectQuery(lookup).WithArgs(identity.entityType, identity.uuid).
			WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(identity.legacyID))
	}

	event := events.Envelope{
		EventType: "order-service.orders.changed", AggregateType: "orders",
		AggregateID: identities[1].uuid,
		Payload:     json.RawMessage(`{"user_id":"01900000-0000-7000-8000-000000000003","gig_id":"01900000-0000-7000-8000-000000000002"}`),
	}
	got, err := normalizeProjectionIDs(context.Background(), tx, event)
	if err != nil {
		t.Fatalf("normalizeProjectionIDs() error = %v", err)
	}
	if got.AggregateID != "11" {
		t.Errorf("normalized aggregate ID = %q, want 11", got.AggregateID)
	}
	var payload map[string]string
	if err := json.Unmarshal(got.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["gig_id"] != "12" || payload["user_id"] != "13" {
		t.Errorf("normalized payload IDs = %#v, want gig_id=12 and user_id=13", payload)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
