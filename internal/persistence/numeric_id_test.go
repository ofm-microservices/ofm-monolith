package persistence

import (
	"context"
	"regexp"
	"testing"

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
