package persistence

import (
	"context"
	"database/sql"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestChatRepositoryParticipantsFallsBackToOrderProjection(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create sql mock: %v", err)
	}
	defer db.Close()

	query := regexp.QuoteMeta(`
		SELECT buyer_id,seller_id FROM chats_by_order WHERE order_id=$1
		UNION ALL
		SELECT buyer_id,seller_user_id AS seller_id FROM orders WHERE order_id=$1
		LIMIT 1`)
	mock.ExpectQuery(query).WithArgs("42").WillReturnRows(
		sqlmock.NewRows([]string{"buyer_id", "seller_id"}).AddRow("100", "200"),
	)

	repo := NewChatRepository(sqlx.NewDb(db, "sqlmock"))
	buyerID, sellerID, err := repo.Participants(context.Background(), "42")
	if err != nil {
		t.Fatalf("Participants returned error: %v", err)
	}
	if buyerID != "100" || sellerID != "200" {
		t.Fatalf("Participants = (%q, %q), want (100, 200)", buyerID, sellerID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

func TestLoadFallbackChatOrderContextUsesOrderProjectionWhenRecoveryContextIsAbsent(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT buyer_id, seller_user_id, COALESCE(gig_id,0) AS gig_id, COALESCE(package_id,0) AS package_id FROM migration_recovery_order_context WHERE order_id=$1`)).
		WithArgs(int64(42)).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT buyer_id, seller_user_id, COALESCE(gig_id,0) AS gig_id, COALESCE(package_id,0) AS package_id FROM orders WHERE order_id=$1`)).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"buyer_id", "seller_user_id", "gig_id", "package_id"}).AddRow(100, 200, 300, 400))

	var buyerID, sellerID, gigID, packageID int64
	err = loadFallbackChatOrderContext(context.Background(), sqlx.NewDb(db, "sqlmock"), 42, &buyerID, &sellerID, &gigID, &packageID)
	if err != nil {
		t.Fatalf("load projected order chat context: %v", err)
	}
	if buyerID != 100 || sellerID != 200 || gigID != 300 || packageID != 400 {
		t.Fatalf("loaded context = (%d,%d,%d,%d), want (100,200,300,400)", buyerID, sellerID, gigID, packageID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

func TestFallbackChatParticipantsUsesOrderProjectionWhenRecoveryContextIsAbsent(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT buyer_id, seller_user_id, COALESCE(gig_id,0) AS gig_id, COALESCE(package_id,0) AS package_id FROM migration_recovery_order_context WHERE order_id=$1`)).
		WithArgs(int64(42)).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT buyer_id, seller_user_id, COALESCE(gig_id,0) AS gig_id, COALESCE(package_id,0) AS package_id FROM orders WHERE order_id=$1`)).
		WithArgs(int64(42)).WillReturnRows(sqlmock.NewRows([]string{"buyer_id", "seller_user_id", "gig_id", "package_id"}).AddRow(100, 200, 300, 400))
	mappingQuery := regexp.QuoteMeta(`SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type='user' AND legacy_id=$1`)
	mock.ExpectQuery(mappingQuery).WithArgs(int64(100)).WillReturnRows(sqlmock.NewRows([]string{"uuid_id"}).AddRow("00000000-0000-7000-8000-000000000100"))
	mock.ExpectQuery(mappingQuery).WithArgs(int64(200)).WillReturnRows(sqlmock.NewRows([]string{"uuid_id"}).AddRow("00000000-0000-7000-8000-000000000200"))

	store := New(sqlx.NewDb(db, "sqlmock"))
	buyer, seller, err := store.FallbackChatParticipants(context.Background(), "42")
	if err != nil {
		t.Fatalf("FallbackChatParticipants returned error: %v", err)
	}
	if buyer != "00000000-0000-7000-8000-000000000100" || seller != "00000000-0000-7000-8000-000000000200" {
		t.Fatalf("participants = (%q, %q), want mapped buyer and seller UUIDs", buyer, seller)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}
