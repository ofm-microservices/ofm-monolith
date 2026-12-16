package persistence

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestNumericIDResolverResolveBatchUsesOneSelect(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	first := "01900000-0000-7000-8000-000000000001"
	second := "01900000-0000-7000-8000-000000000002"
	query := mock.ExpectQuery(regexp.QuoteMeta("SELECT entity_type, uuid_id::text AS uuid_id, legacy_id FROM migration_id_mapping WHERE uuid_id IN ($1::uuid,$2::uuid)"))
	query.WithArgs(first, second).WillReturnRows(sqlmock.NewRows([]string{"entity_type", "uuid_id", "legacy_id"}).
		AddRow("gig", first, int64(41)).
		AddRow("package", second, int64(42)))

	resolver, err := NewNumericIDResolver(sqlx.NewDb(db, "sqlmock"))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolver.ResolveBatch(context.Background(), []string{first, second})
	if err != nil {
		t.Fatal(err)
	}
	if resolved[first] != 41 || resolved[second] != 42 {
		t.Fatalf("unexpected batch mapping: %#v", resolved)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestNumericIDResolverExternalAnyUsesFallbackTransaction(t *testing.T) {
	rawDB, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer rawDB.Close()
	rawDB.SetMaxOpenConns(1)
	db := sqlx.NewDb(rawDB, "sqlmock")
	resolver, err := NewNumericIDResolver(db)
	if err != nil {
		t.Fatal(err)
	}

	mock.ExpectBegin()
	query := mock.ExpectQuery(regexp.QuoteMeta(`SELECT uuid_id::text FROM migration_id_mapping WHERE legacy_id=$1 LIMIT 1`))
	query.WithArgs(int64(1042)).WillReturnRows(sqlmock.NewRows([]string{"uuid_id"}).AddRow("01900000-0000-7000-8000-000000001042"))
	mock.ExpectRollback()

	tx, err := db.BeginTxx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(WithTransaction(context.Background(), &TransactionState{Tx: tx}), 100*time.Millisecond)
	defer cancel()

	got, err := resolver.ExternalAny(ctx, 1042)
	if err != nil || got != "01900000-0000-7000-8000-000000001042" {
		t.Fatalf("ExternalAny with a request transaction = %q, %v; want mapped UUID", got, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestNumericIDResolverExternalPrincipalMapsLegacyUserToUUID(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const legacyID = "96785126"
	const userUUID = "01900000-0000-7000-8000-000000000026"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2")).
		WithArgs("user", int64(96785126)).
		WillReturnRows(sqlmock.NewRows([]string{"uuid_id"}).AddRow(userUUID))
	resolver, err := NewNumericIDResolver(sqlx.NewDb(db, "sqlmock"))
	if err != nil {
		t.Fatal(err)
	}

	got, err := resolver.ExternalPrincipal(context.Background(), legacyID)
	if err != nil || got != userUUID {
		t.Fatalf("ExternalPrincipal(%q) = %q, %v; want %q", legacyID, got, err, userUUID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestNumericIDResolverExternalPrincipalKeepsUUID(t *testing.T) {
	resolver, err := NewNumericIDResolver(sqlx.NewDb(nil, "sqlmock"))
	if err != nil {
		t.Fatal(err)
	}
	const value = "01900000-0000-7000-8000-000000000027"
	got, err := resolver.ExternalPrincipal(context.Background(), value)
	if err != nil || got != value {
		t.Fatalf("ExternalPrincipal(%q) = %q, %v; want unchanged UUID", value, got, err)
	}
}

func TestNumericIDResolverResolveBatchEmptyDoesNotQuery(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	resolver, err := NewNumericIDResolver(sqlx.NewDb(db, "sqlmock"))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolver.ResolveBatch(context.Background(), nil)
	if err != nil || len(resolved) != 0 {
		t.Fatalf("resolved=%#v err=%v", resolved, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestNumericIDResolverResolveBatchTypedFiltersEntityType(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	value := "01900000-0000-7000-8000-000000000009"
	query := mock.ExpectQuery(regexp.QuoteMeta("SELECT entity_type, uuid_id::text AS uuid_id, legacy_id FROM migration_id_mapping WHERE uuid_id IN ($1::uuid)"))
	query.WithArgs(value).WillReturnRows(sqlmock.NewRows([]string{"entity_type", "uuid_id", "legacy_id"}).
		AddRow("gig", value, int64(91)).
		AddRow("package", value, int64(92)))
	resolver, err := NewNumericIDResolver(sqlx.NewDb(db, "sqlmock"))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolver.ResolveBatchTyped(context.Background(), []IdentityRef{{Value: value, EntityType: "package"}})
	if err != nil || resolved["package\x00"+value] != 92 {
		t.Fatalf("resolved=%#v err=%v", resolved, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestNumericIDResolverUsesFallbackGigMappingForQuestionIDs(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	value := "01900000-0000-7000-8000-000000000019"
	query := mock.ExpectQuery(regexp.QuoteMeta("SELECT entity_type, uuid_id::text AS uuid_id, legacy_id FROM migration_id_mapping WHERE uuid_id IN ($1::uuid)"))
	query.WithArgs(value).WillReturnRows(sqlmock.NewRows([]string{"entity_type", "uuid_id", "legacy_id"}).
		AddRow("gig", value, int64(419)).
		AddRow("question", value, int64(420)))
	alias := mock.ExpectQuery(regexp.QuoteMeta("SELECT m.entity_type, m.uuid_id::text AS uuid_id, m.legacy_id FROM migration_id_mapping m JOIN service_questions q ON q.question_id=m.legacy_id WHERE m.entity_type='gig' AND m.uuid_id IN ($1::uuid)"))
	alias.WithArgs(value).WillReturnRows(sqlmock.NewRows([]string{"entity_type", "uuid_id", "legacy_id"}).AddRow("gig", value, int64(419)))

	resolver, err := NewNumericIDResolver(sqlx.NewDb(db, "sqlmock"))
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := resolver.ResolveBatchTyped(context.Background(), []IdentityRef{{Value: value, EntityType: "question"}})
	if err != nil || resolved["question\x00"+value] != 419 {
		t.Fatalf("resolved=%#v err=%v, want question mapping 419", resolved, err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
