package persistence

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestProjectionIdentityResolverIsStable(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	mock.ExpectBegin()
	tx, err := sqlx.NewDb(db, "sqlmock").Beginx()
	if err != nil {
		t.Fatal(err)
	}
	exec := mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_id_mapping"))
	exec.WithArgs("category", "01900000-0000-7000-8000-000000000001").WillReturnResult(sqlmock.NewResult(1, 1))
	query := mock.ExpectQuery(regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping"))
	query.WithArgs("category", "01900000-0000-7000-8000-000000000001").WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(int64(42)))
	resolver, err := NewProjectionIdentityResolver(tx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := resolver.ResolveOrCreate(context.Background(), "category", "01900000-0000-7000-8000-000000000001")
	if err != nil || id != 42 {
		t.Fatalf("id=%d err=%v", id, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback()
}

func TestProjectionIdentityResolverReusesFallbackQuestionIdentity(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	value := "01900000-0000-7000-8000-000000000019"
	mock.ExpectBegin()
	tx, err := sqlx.NewDb(db, "sqlmock").Beginx()
	if err != nil {
		t.Fatal(err)
	}
	query := mock.ExpectQuery(regexp.QuoteMeta("SELECT m.legacy_id FROM migration_id_mapping m JOIN service_questions q ON q.question_id=m.legacy_id WHERE m.entity_type='gig' AND m.uuid_id=$1::uuid LIMIT 1"))
	query.WithArgs(value).WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(int64(419)))
	resolver, err := NewProjectionIdentityResolver(tx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := resolver.ResolveOrCreate(context.Background(), "question", value)
	if err != nil || id != 419 {
		t.Fatalf("id=%d err=%v, want fallback question identity 419", id, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback()
}
