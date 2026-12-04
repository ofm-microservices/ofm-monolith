package persistence

import (
	"context"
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
