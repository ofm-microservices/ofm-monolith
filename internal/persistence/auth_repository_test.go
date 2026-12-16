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

func TestUpsertProfileUsesDistinctPlaceholderWhenProfileHasNoEmail(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewAuthRepository(New(sqlx.NewDb(db, "sqlmock")))

	query := regexp.QuoteMeta("INSERT INTO users") + `.*email=CASE WHEN NULLIF\(\$12,''\) IS NOT NULL THEN EXCLUDED\.email ELSE users\.email END`
	mock.ExpectExec(query).
		WithArgs("user-uuid", "pending+user-uuid@invalid.local", "buyer", "", "", "", "", false, "pending_registration", "", false, "").
		WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpsertProfile(context.Background(), ProfileRecord{UserID: "user-uuid", Username: "buyer", Status: "pending_registration"}); err != nil {
		t.Fatalf("UpsertProfile without auth-owned email should succeed: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAuthRepositoryCompletesProjectedRegistration(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dbConn := sqlx.NewDb(db, "sqlmock")
	mock.ExpectBegin()
	tx, err := dbConn.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}

	userUpsert := `INSERT INTO users (user_id,client_id,email,username,first_name,surname,password_hash,role,avatar_url,about,is_active,status,created_at,updated_at)`
	mock.ExpectExec(regexp.QuoteMeta(userUpsert)).
		WithArgs("user-1", "client-1", "buyer@example.test", "buyer", "Buyer", "One", "hash", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	credentialUpsert := `INSERT INTO auth_credentials (user_id,email,username,password_hash,email_verified,status,created_at,updated_at)`
	mock.ExpectExec(regexp.QuoteMeta(credentialUpsert)).
		WithArgs("user-1", "buyer@example.test", "buyer", "hash", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))

	repo := NewAuthRepository(New(dbConn))
	err = repo.CreateUser(context.Background(), tx, UserRecord{
		UserID: "user-1", ClientID: "client-1", Email: "buyer@example.test", Username: "buyer",
		FirstName: "Buyer", Surname: "One", PasswordHash: "hash",
	})
	if err != nil {
		t.Fatalf("CreateUser should promote matching provisional projection: %v", err)
	}
	mock.ExpectRollback()
	_ = tx.Rollback()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAuthRepositoryRejectsNonProvisionalRegistrationConflict(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dbConn := sqlx.NewDb(db, "sqlmock")
	mock.ExpectBegin()
	tx, err := dbConn.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	userUpsert := `INSERT INTO users (user_id,client_id,email,username,first_name,surname,password_hash,role,avatar_url,about,is_active,status,created_at,updated_at)`
	mock.ExpectExec(regexp.QuoteMeta(userUpsert)).
		WithArgs("user-1", "client-1", "buyer@example.test", "buyer", "Buyer", "One", "hash", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 0))

	repo := NewAuthRepository(New(dbConn))
	err = repo.CreateUser(context.Background(), tx, UserRecord{
		UserID: "user-1", ClientID: "client-1", Email: "buyer@example.test", Username: "buyer",
		FirstName: "Buyer", Surname: "One", PasswordHash: "hash",
	})
	if err == nil {
		t.Fatal("CreateUser accepted a conflicting non-provisional identity")
	}
	mock.ExpectRollback()
	_ = tx.Rollback()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestAuthRepositoryRejectsCredentialConflictAfterUserPromotion(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dbConn := sqlx.NewDb(db, "sqlmock")
	mock.ExpectBegin()
	tx, err := dbConn.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	userUpsert := `INSERT INTO users (user_id,client_id,email,username,first_name,surname,password_hash,role,avatar_url,about,is_active,status,created_at,updated_at)`
	mock.ExpectExec(regexp.QuoteMeta(userUpsert)).
		WithArgs("user-1", "client-1", "buyer@example.test", "buyer", "Buyer", "One", "hash", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 1))
	credentialUpsert := `INSERT INTO auth_credentials (user_id,email,username,password_hash,email_verified,status,created_at,updated_at)`
	mock.ExpectExec(regexp.QuoteMeta(credentialUpsert)).
		WithArgs("user-1", "buyer@example.test", "buyer", "hash", sqlmock.AnyArg()).
		WillReturnResult(sqlmock.NewResult(0, 0))

	repo := NewAuthRepository(New(dbConn))
	err = repo.CreateUser(context.Background(), tx, UserRecord{
		UserID: "user-1", ClientID: "client-1", Email: "buyer@example.test", Username: "buyer",
		FirstName: "Buyer", Surname: "One", PasswordHash: "hash",
	})
	if err == nil {
		t.Fatal("CreateUser accepted a conflicting credential identity")
	}
	mock.ExpectRollback()
	_ = tx.Rollback()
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
