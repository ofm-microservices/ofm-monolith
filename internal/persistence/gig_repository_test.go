package persistence

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

func TestGigRepositorySharedWriteMethods(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewGigRepository(New(sqlx.NewDb(db, "sqlmock")))
	gigID := uuid.New()
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO services")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.CreateDraft(context.Background(), gigID.String(), "seller", "draft", time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("UPDATE services")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpdateBasicInfo(context.Background(), gigID.String(), "seller", "title", "short", "description", 1, "USD"); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO packages")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpsertPackage(context.Background(), uuid.New().String(), gigID.String(), "basic", "desc", 3, 100, 1); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
