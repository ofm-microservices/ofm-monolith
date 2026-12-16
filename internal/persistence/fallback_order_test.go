package persistence

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestNormalizeFallbackOrderPayloadCarriesSnapshotForRecovery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const gigID = "01900000-0000-7000-8000-000000000041"
	const packageID = "01900000-0000-7000-8000-000000000042"
	const sellerID = "01900000-0000-7000-8000-000000000043"
	const pictureFileID = "01900000-0000-7000-8000-000000000044"
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping WHERE entity_type='gig' AND uuid_id=$1::uuid")).
		WithArgs(gigID).
		WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(41))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping WHERE entity_type='package' AND uuid_id=$1::uuid")).
		WithArgs(packageID).
		WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(42))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT s.gig_id::text AS gig_id, s.seller_user_id::text AS seller_id, s.seller_username, s.title AS gig_title, COALESCE(s.picture_file_id::text, '') AS picture_file_id, s.currency, s.status, p.package_id::text AS package_id, p.tier AS package_title, p.description AS package_description, p.delivery_days, p.price_cents FROM services s JOIN packages p ON p.gig_id=s.gig_id WHERE s.gig_id=$1 AND p.package_id=$2")).
		WithArgs(int64(41), int64(42)).
		WillReturnRows(sqlmock.NewRows([]string{"gig_id", "seller_id", "seller_username", "gig_title", "picture_file_id", "currency", "status", "package_id", "package_title", "package_description", "delivery_days", "price_cents"}).
			AddRow(int64(41), int64(43), "seller", "Logo design", "54", "USD", "published", int64(42), "basic", "Description", 3, 12500))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2")).
		WithArgs("user", int64(43)).
		WillReturnRows(sqlmock.NewRows([]string{"uuid_id"}).AddRow(sellerID))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2")).
		WithArgs("file", int64(54)).
		WillReturnRows(sqlmock.NewRows([]string{"uuid_id"}).AddRow(pictureFileID))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT m.uuid_id::text AS id, q.content AS text, q.sort_order FROM service_questions q JOIN migration_id_mapping m ON m.entity_type='question' AND m.legacy_id=q.question_id WHERE q.gig_id=$1 ORDER BY q.sort_order, q.question_id")).
		WithArgs(int64(41)).
		WillReturnRows(sqlmock.NewRows([]string{"id", "text", "sort_order"}).AddRow("01900000-0000-7000-8000-000000000045", "Reference?", 1))

	store := &Store{db: sqlx.NewDb(db, "sqlmock")}
	tx := store.db.MustBegin()
	mock.ExpectRollback()
	got, err := store.NormalizeFallbackOrderPayload(context.Background(), tx, []byte(`{"gig_id":"`+gigID+`","package_id":"`+packageID+`"}`), "01900000-0000-7000-8000-000000000045", "01900000-0000-7000-8000-000000000046")
	if err != nil {
		t.Fatalf("NormalizeFallbackOrderPayload: %v", err)
	}
	var payload struct {
		SellerID string `json:"seller_id"`
		Snapshot struct {
			GigID         string `json:"gig_id"`
			PackageID     string `json:"package_id"`
			SellerID      string `json:"seller_id"`
			GigTitle      string `json:"gig_title"`
			PictureFileID string `json:"picture_file_id"`
			PriceCents    int64  `json:"price_cents"`
			Questions     []struct {
				ID string `json:"id"`
			} `json:"questions"`
		} `json:"snapshot"`
	}
	if err := json.Unmarshal(got, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.SellerID != sellerID || payload.Snapshot.GigID != gigID || payload.Snapshot.PackageID != packageID || payload.Snapshot.SellerID != payload.SellerID || payload.Snapshot.GigTitle != "Logo design" || payload.Snapshot.PictureFileID != pictureFileID || payload.Snapshot.PriceCents != 12500 || len(payload.Snapshot.Questions) != 1 {
		t.Fatalf("fallback recovery payload missing canonical order snapshot: %+v", payload)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
