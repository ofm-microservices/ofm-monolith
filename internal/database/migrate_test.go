package database

import (
	"context"
	"regexp"
	"testing"
	"testing/fstest"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestApplyPostgresMigrationsRunsSortedFilesAndIsIdempotent(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sqlDB := sqlx.NewDb(db, "sqlmock")
	migrations := fstest.MapFS{
		"002_second.up.sql": &fstest.MapFile{Data: []byte("CREATE TABLE second (id integer);")},
		"001_first.up.sql":  &fstest.MapFile{Data: []byte("CREATE TABLE first (id integer);")},
	}
	mock.ExpectExec(regexp.QuoteMeta("CREATE TABLE IF NOT EXISTS monolith_schema_migrations")).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM monolith_schema_migrations WHERE version=$1)")).WithArgs("001_first.up.sql").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("CREATE TABLE first (id integer);")).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO monolith_schema_migrations (version)")).WithArgs("001_first.up.sql").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM monolith_schema_migrations WHERE version=$1)")).WithArgs("002_second.up.sql").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	if err := applyPostgresMigrations(context.Background(), sqlDB, migrations); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestApplyPostgresMigrationsRecognizesLegacyFilename(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sqlDB := sqlx.NewDb(db, "sqlmock")
	migrations := fstest.MapFS{
		"000026_numeric_only_projection.up.sql": &fstest.MapFile{Data: []byte("DROP TABLE legacy_projection;")},
	}
	mock.ExpectExec(regexp.QuoteMeta("CREATE TABLE IF NOT EXISTS monolith_schema_migrations")).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM monolith_schema_migrations WHERE version=$1)")).WithArgs("000026_numeric_only_projection.up.sql").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM monolith_schema_migrations WHERE version=$1")).WithArgs("024_numeric_only_projection.up.sql").WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	if err := applyPostgresMigrations(context.Background(), sqlDB, migrations); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
