package persistence

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestOrderRepositoryWritesSharedTransitions(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(sqlx.NewDb(db, "sqlmock"))
	repo := NewOrderRepository(store)
	txDB, txMock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer txDB.Close()
	tx := sqlx.NewDb(txDB, "sqlmock")
	_ = tx
	_ = mock
	// The repository contract is exercised through a real sqlmock transaction.
	txMock.ExpectBegin()
	dbx := sqlx.NewDb(txDB, "sqlmock")
	transaction, err := dbx.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	txMock.ExpectExec(regexp.QuoteMeta("INSERT INTO orders")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.Create(context.Background(), transaction, OrderRecord{OrderID: "o", SagaID: "s", BuyerID: "b", SellerUserID: "seller", GigID: "g", PackageID: "p", IdempotencyKey: "id"}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	txMock.ExpectRollback()
	_ = transaction.Rollback()
	if err := txMock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOrderRepositoryAcceptRejectsNonOwner(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := New(sqlx.NewDb(db, "sqlmock"))
	repo := NewOrderRepository(store)
	mock.ExpectBegin()
	queryExpectation := mock.ExpectQuery(regexp.QuoteMeta("SELECT status FROM orders WHERE order_id=$1 FOR UPDATE"))
	queryExpectation.WithArgs("order-1").WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("delivered"))
	updateExpectation := mock.ExpectExec(regexp.QuoteMeta("UPDATE orders SET status='completed'"))
	updateExpectation.WithArgs("order-1", "buyer-2").WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectRollback()
	tx, err := store.DB().Beginx()
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Accept(context.Background(), tx, "order-1", "buyer-2"); err == nil {
		t.Fatal("non-owner acceptance must fail")
	}
	_ = tx.Rollback()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOrderRepositoryAllowsRedeliveryAfterRevisionRequest(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dbConn := sqlx.NewDb(db, "sqlmock")
	repo := NewOrderRepository(New(dbConn))

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT buyer_id,seller_user_id,status FROM orders WHERE order_id=$1 FOR UPDATE")).
		WithArgs("order-1").WillReturnRows(sqlmock.NewRows([]string{"buyer_id", "seller_user_id", "status"}).AddRow("buyer-1", "seller-1", "revision_requested"))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO order_deliveries (order_id,seller_id,delivery_message,created_at) VALUES ($1,$2,$3,now()) ON CONFLICT (order_id) DO UPDATE SET seller_id=EXCLUDED.seller_id,delivery_message=EXCLUDED.delivery_message,created_at=now()")).
		WithArgs("order-1", "seller-1", "revised delivery").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM order_delivery_files WHERE order_id=$1")).
		WithArgs("order-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO order_delivery_files (order_id,file_id,sort_order,created_at) VALUES ($1,$2,$3,now())")).
		WithArgs("order-1", "new-file", 0).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE orders SET status='delivered',delivered_at=now(),updated_at=now() WHERE order_id=$1")).
		WithArgs("order-1").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()

	tx, err := dbConn.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Deliver(context.Background(), tx, DeliveryRecord{OrderID: "order-1", SellerID: "seller-1", Message: "revised delivery", AttachmentIDs: []string{"new-file"}}); err != nil {
		t.Fatalf("redelivery after revision request: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit redelivery: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOrderProjectionDoesNotRegressFallbackOrderToInitialState(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewOrderRepository(New(sqlx.NewDb(db, "sqlmock")))
	mock.ExpectExec("INSERT INTO orders.*status=CASE WHEN EXCLUDED.status='requirements_pending'").
		WillReturnResult(sqlmock.NewResult(0, 1))

	err = repo.Upsert(context.Background(), OrderRecord{
		OrderID: "order-1", SagaID: "saga-1", BuyerID: "buyer-1", SellerUserID: "seller-1",
		GigID: "gig-1", PackageID: "package-1", Status: "requirements_pending", IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("upsert initial CDC projection: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestOrderProjectionDoesNotOverwriteNewerFallbackCompletion(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewOrderRepository(New(sqlx.NewDb(db, "sqlmock")))
	mock.ExpectExec("INSERT INTO orders.*WHERE EXCLUDED.updated_at >= orders.updated_at").
		WillReturnResult(sqlmock.NewResult(0, 0))

	err = repo.Upsert(context.Background(), OrderRecord{
		OrderID: "order-1", SagaID: "saga-1", BuyerID: "buyer-1", SellerUserID: "seller-1",
		GigID: "gig-1", PackageID: "package-1", Status: "delivered", IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("apply stale CDC projection after fallback completion: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("projection upsert did not guard newer fallback state: %v", err)
	}
}
