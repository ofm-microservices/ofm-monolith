package database

import (
	"context"
	"fmt"
	"io/fs"
	"sort"

	"github.com/jmoiron/sqlx"
	postgresmigration "ofm_backend/migration/postgres"
)

// legacyMigrationNames maps migration filenames used by older deployments to
// their normalized six-digit names. It prevents a filename cleanup from
// reapplying migrations that are already recorded in a running database.
var legacyMigrationNames = map[string]string{
	"000026_numeric_only_projection.up.sql":                  "024_numeric_only_projection.up.sql",
	"000027_numeric_projection_foreign_keys.up.sql":          "025_numeric_projection_foreign_keys.up.sql",
	"000028_numeric_optional_foreign_keys.up.sql":            "026_numeric_optional_foreign_keys.up.sql",
	"000029_numeric_entity_foreign_keys.up.sql":              "027_numeric_entity_foreign_keys.up.sql",
	"000030_restore_numeric_projection_uniques.up.sql":       "028_restore_numeric_projection_uniques.up.sql",
	"000031_recovery_order_context.up.sql":                   "029_recovery_order_context.up.sql",
	"000032_recovery_order_dependencies.up.sql":              "030_recovery_order_dependencies.up.sql",
	"000033_signup_recovery_idempotency.up.sql":              "031_signup_recovery_idempotency.up.sql",
	"000034_add_fallback_idempotency_unique_index.up.sql":    "032_add_fallback_idempotency_unique_index.up.sql",
	"000035_add_fallback_outbox_command_unique_index.up.sql": "033_add_fallback_outbox_command_unique_index.up.sql",
	"000036_make_user_avatar_optional.up.sql":                "034_make_user_avatar_optional.up.sql",
	"000037_fallback_operation_uuid_text.up.sql":             "035_fallback_operation_uuid_text.up.sql",
	"000038_fallback_outbox_replica_identity.up.sql":         "036_fallback_outbox_replica_identity.up.sql",
	"000039_reconcile_order_recovery_fixture.up.sql":         "037_reconcile_order_recovery_fixture.up.sql",
}

// ApplyPostgresMigrations applies each unapplied monolith schema migration in
// filename order. The runner is intentionally small and PostgreSQL-specific:
// each migration file is executed as one transaction and recorded only after
// its transaction succeeds.
func ApplyPostgresMigrations(ctx context.Context, db *sqlx.DB) error {
	return applyPostgresMigrations(ctx, db, postgresmigration.Files)
}

func applyPostgresMigrations(ctx context.Context, db *sqlx.DB, migrationFS fs.FS) error {
	if db == nil {
		return fmt.Errorf("postgres migration database is nil")
	}
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS monolith_schema_migrations (version text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		return fmt.Errorf("create monolith migration table: %w", err)
	}
	entries, err := fs.Glob(migrationFS, "*.up.sql")
	if err != nil {
		return fmt.Errorf("list monolith migrations: %w", err)
	}
	sort.Strings(entries)
	for _, name := range entries {
		var applied bool
		if err := db.GetContext(ctx, &applied, `SELECT EXISTS (SELECT 1 FROM monolith_schema_migrations WHERE version=$1)`, name); err != nil {
			return fmt.Errorf("check monolith migration %s: %w", name, err)
		}
		if !applied {
			if legacyName, ok := legacyMigrationNames[name]; ok {
				if err := db.GetContext(ctx, &applied, `SELECT EXISTS (SELECT 1 FROM monolith_schema_migrations WHERE version=$1)`, legacyName); err != nil {
					return fmt.Errorf("check legacy monolith migration %s: %w", legacyName, err)
				}
			}
		}
		if applied {
			continue
		}
		sqlBytes, err := fs.ReadFile(migrationFS, name)
		if err != nil {
			return fmt.Errorf("read monolith migration %s: %w", name, err)
		}
		tx, err := db.BeginTxx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin monolith migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, string(sqlBytes)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply monolith migration %s: %w", name, err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO monolith_schema_migrations (version) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record monolith migration %s: %w", name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit monolith migration %s: %w", name, err)
		}
	}
	return nil
}
