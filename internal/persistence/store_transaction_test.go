package persistence

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestFallbackTransactionBridgeUsesOneCommit(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New: %v", err)
	}
	defer db.Close()
	store := New(sqlx.NewDb(db, "sqlmock"))

	mock.ExpectBegin()
	tx, err := store.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatalf("BeginTxx: %v", err)
	}
	state := &TransactionState{Tx: tx}
	ctx := WithTransaction(context.Background(), state)
	mock.ExpectExec("UPDATE fallback_state").WillReturnResult(sqlmock.NewResult(0, 1))
	if _, err := store.ExecContext(ctx, "UPDATE fallback_state SET committed=true"); err != nil {
		t.Fatalf("ExecContext: %v", err)
	}
	mock.ExpectCommit()
	if err := CommitContext(ctx, tx); err != nil {
		t.Fatalf("CommitContext: %v", err)
	}
	if !state.Committed {
		t.Fatal("transaction state was not marked committed")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("sql expectations: %v", err)
	}
}
