package persistence

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestNormalizeFallbackOrderPayloadUsesPublishedGigProjectionWithoutPolling(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const gigID = "01900000-0000-7000-8000-000000000051"
	const packageID = "01900000-0000-7000-8000-000000000052"
	const sellerID = "01900000-0000-7000-8000-000000000053"

	mock.ExpectBegin()
	gigMapping := mock.ExpectQuery(regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping WHERE entity_type='gig' AND uuid_id=$1::uuid"))
	gigMapping.WithArgs(gigID).WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(51))
	packageMapping := mock.ExpectQuery(regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping WHERE entity_type='package' AND uuid_id=$1::uuid"))
	packageMapping.WithArgs(packageID).WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(52))
	snapshot := mock.ExpectQuery(regexp.QuoteMeta("SELECT s.gig_id::text AS gig_id, s.seller_user_id::text AS seller_id, s.seller_username, s.title AS gig_title, COALESCE(s.picture_file_id::text, '') AS picture_file_id, s.currency, s.status, p.package_id::text AS package_id, p.tier AS package_title, p.description AS package_description, p.delivery_days, p.price_cents FROM services s JOIN packages p ON p.gig_id=s.gig_id WHERE s.gig_id=$1 AND p.package_id=$2"))
	snapshot.WithArgs(int64(51), int64(52)).WillReturnRows(sqlmock.NewRows([]string{"gig_id", "seller_id", "seller_username", "gig_title", "picture_file_id", "currency", "status", "package_id", "package_title", "package_description", "delivery_days", "price_cents"}).AddRow(int64(51), int64(53), "seller", "Logo design", "", "USD", "published", int64(52), "basic", "Description", 3, 12500))
	sellerMapping := mock.ExpectQuery(regexp.QuoteMeta("SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2"))
	sellerMapping.WithArgs("user", int64(53)).WillReturnRows(sqlmock.NewRows([]string{"uuid_id"}).AddRow(sellerID))
	questions := mock.ExpectQuery(regexp.QuoteMeta("SELECT m.uuid_id::text AS id, q.content AS text, q.sort_order FROM service_questions q JOIN migration_id_mapping m ON m.entity_type='question' AND m.legacy_id=q.question_id WHERE q.gig_id=$1 ORDER BY q.sort_order, q.question_id"))
	questions.WithArgs(int64(51)).WillReturnRows(sqlmock.NewRows([]string{"id", "text", "sort_order"}))
	mock.ExpectRollback()

	store := &Store{db: sqlx.NewDb(db, "sqlmock")}
	tx := store.db.MustBegin()
	payload, err := store.NormalizeFallbackOrderPayload(context.Background(), tx, []byte(`{"gig_id":"`+gigID+`","package_id":"`+packageID+`"}`), "01900000-0000-7000-8000-000000000054", "01900000-0000-7000-8000-000000000055")
	if err != nil {
		t.Fatalf("NormalizeFallbackOrderPayload: %v", err)
	}
	var got struct {
		Snapshot FallbackOrderSnapshot `json:"snapshot"`
	}
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Snapshot.GigPublished {
		t.Fatalf("fallback used stale unpublished projection snapshot: %+v", got.Snapshot)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
