//go:build integration

package persistence

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

func TestPostgresSearchKeysetIntegration(t *testing.T) {
	testcontainers.SkipIfProviderIsNotHealthy(t)
	ctx := context.Background()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "postgres:16-alpine",
			ExposedPorts: []string{"5432/tcp"},
			Env:          map[string]string{"POSTGRES_USER": "test", "POSTGRES_PASSWORD": "test", "POSTGRES_DB": "test"},
			WaitingFor:   wait.ForListeningPort("5432/tcp"),
		},
		Started: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer container.Terminate(ctx)
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := container.MappedPort(ctx, "5432")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlx.ConnectContext(ctx, "pgx", fmt.Sprintf("postgres://test:test@%s:%s/test?sslmode=disable", host, port.Port()))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	applyPostgresMigrations(t, db)

	_, err = db.ExecContext(ctx, `INSERT INTO users (user_id,username,email) VALUES ('00000000-0000-0000-0000-000000000002','fixture-seller','seller@example.test')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,status,title,description,currency) VALUES ('00000000-0000-0000-0000-000000000001','00000000-0000-0000-0000-000000000002','fixture','published','Fixture gig','search fixture','USD')`)
	if err != nil {
		t.Fatal(err)
	}
	store := New(db)
	rows, err := store.SearchGigs(ctx, SearchQuery{Query: "fixture", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != "00000000-0000-0000-0000-000000000001" {
		t.Fatalf("unexpected search rows: %#v", rows)
	}
	fuzzyRows, err := store.SearchGigs(ctx, SearchQuery{Query: "fixtur", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(fuzzyRows) != 1 || fuzzyRows[0].ID != "00000000-0000-0000-0000-000000000001" {
		t.Fatalf("fuzzy search mismatch: %#v", fuzzyRows)
	}
	defaultLimitRows, err := store.SearchGigs(ctx, SearchQuery{Query: "  FIXTURE!!!  "})
	if err != nil {
		t.Fatalf("default-limit search: %v", err)
	}
	if len(defaultLimitRows) != 1 || defaultLimitRows[0].ID != "00000000-0000-0000-0000-000000000001" {
		t.Fatalf("trimmed/default-limit search mismatch: %#v", defaultLimitRows)
	}
	for _, tc := range []struct {
		name  string
		query string
		count int
	}{
		{name: "single typo", query: "fxture", count: 1},
		{name: "prefix", query: "Fix", count: 1},
		{name: "punctuation", query: "fixture---", count: 1},
		{name: "no hit", query: "zzzz-no-such-gig", count: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.SearchGigs(ctx, SearchQuery{Query: tc.query, Limit: 20})
			if err != nil {
				t.Fatalf("search %q: %v", tc.query, err)
			}
			if len(got) != tc.count {
				t.Fatalf("search %q returned %d rows, want %d: %#v", tc.query, len(got), tc.count, got)
			}
		})
	}
	if ValidateSearchCursor(EncodeSearchCursor(rows[0], 0, "fixture")) != nil {
		t.Fatal("search cursor should round-trip")
	}
	_, err = db.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,status,title,description,currency) VALUES
		('00000000-0000-0000-0000-000000000010','00000000-0000-0000-0000-000000000002','alpha-title','published','Alpha design service','general description','USD'),
		('00000000-0000-0000-0000-000000000011','00000000-0000-0000-0000-000000000002','alpha-description','published','General design service','alpha description detail','USD')`)
	if err != nil {
		t.Fatal(err)
	}
	ranked, err := store.SearchGigs(ctx, SearchQuery{Query: "alpha", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(ranked) != 2 || ranked[0].ID != "00000000-0000-0000-0000-000000000010" {
		t.Fatalf("title-boost ranking mismatch: %#v", ranked)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO services (gig_id,seller_user_id,slug,status,title,description,currency) VALUES
		('00000000-0000-0000-0000-000000000020','00000000-0000-0000-0000-000000000002','draft-alpha','draft','Alpha hidden draft','alpha','USD'),
		('00000000-0000-0000-0000-000000000021','00000000-0000-0000-0000-000000000002','paused-alpha','paused','Alpha hidden paused','alpha','USD')`)
	if err != nil {
		t.Fatal(err)
	}
	visible, err := store.SearchGigs(ctx, SearchQuery{Query: "ALPHA!!!", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 2 || visible[0].ID != "00000000-0000-0000-0000-000000000010" {
		t.Fatalf("visibility/punctuation search mismatch: %#v", visible)
	}
	page, err := store.SearchGigs(ctx, SearchQuery{Query: "alpha", Limit: 1, Cursor: EncodeSearchCursor(ranked[0], 0, "alpha")})
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 1 || page[0].ID != "00000000-0000-0000-0000-000000000011" {
		t.Fatalf("keyset boundary mismatch: %#v", page)
	}
}

func applyPostgresMigrations(t *testing.T, db *sqlx.DB) {
	t.Helper()
	root := filepath.Join("..", "..", "migration", "postgres")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	paths := make([]string, 0)
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) == ".sql" && filepath.Base(entry.Name()) != "000000_create_legacy_projection_base.down.sql" {
			if len(entry.Name()) > 3 && entry.Name()[len(entry.Name())-7:] == ".up.sql" {
				paths = append(paths, filepath.Join(root, entry.Name()))
			}
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		sqlText, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(sqlText)); err != nil {
			t.Fatalf("apply %s: %v", path, err)
		}
	}
}
