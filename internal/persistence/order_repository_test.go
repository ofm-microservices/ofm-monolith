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
