package persistence

import (
	"context"
	"github.com/google/uuid"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestAuthRepositoryWritesProjectionAndBlacklist(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewAuthRepository(New(sqlx.NewDb(db, "sqlmock")))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO blacklisted_tokens")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.BlacklistTokens(context.Background(), "access"); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO users")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpsertCredentials(context.Background(), "user", "email", "name"); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("UPDATE users")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.DeactivateCredentials(context.Background(), "user"); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAuthRepositoryVerifiesOnlyLiveSignupSession(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewAuthRepository(New(sqlx.NewDb(db, "sqlmock")))
	expectation := mock.ExpectQuery(regexp.QuoteMeta("UPDATE signup_sessions SET status='verified'"))
	expectation = expectation.WithArgs(sqlmock.AnyArg(), sqlmock.AnyArg(), "123456")
	expectation.WillReturnRows(sqlmock.NewRows([]string{"status"}).AddRow("verified"))
	status, err := repo.VerifySignupSession(context.Background(), uuid.New().String(), uuid.New().String(), "123456")
	if err != nil || status != "verified" {
		t.Fatalf("status=%q err=%v", status, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
