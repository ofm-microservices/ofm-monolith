package migration

import (
	"context"
	"database/sql"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"ofm_backend/internal/persistence"
)

func TestRecoveryCompletionRekeysReviewProjectionToReservedIdentity(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	c := &Consumer{db: persistence.New(sqlx.NewDb(db, "sqlmock"))}
	mock.ExpectBegin()
	tx, err := sqlx.NewDb(db, "sqlmock").Beginx()
	if err != nil {
		t.Fatal(err)
	}
	event := events.Envelope{
		EventID: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", EventType: "migration.recovery.completed",
		AggregateType: "reviews", AggregateID: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		CommandID: "cccccccc-cccc-4ccc-8ccc-cccccccccccc",
	}

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT legacy_id,command_id FROM migration_fallback_operations WHERE command_id=$1 AND aggregate_type=$2 AND legacy_id IS NOT NULL ORDER BY created_at LIMIT 1`)).
		WithArgs(event.CommandID, "review").
		WillReturnRows(sqlmock.NewRows([]string{"legacy_id", "command_id"}).AddRow(int64(51689715), event.CommandID))
	mock.ExpectExec(regexp.QuoteMeta(`SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`)).
		WithArgs("review:51689715").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2 FOR UPDATE`)).
		WithArgs("review", int64(51689715)).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(regexp.QuoteMeta(`SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid FOR UPDATE`)).
		WithArgs("review", event.AggregateID).
		WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(int64(51689965)))
	mock.ExpectExec(regexp.QuoteMeta(`DELETE FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid`)).
		WithArgs("review", event.AggregateID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO migration_id_mapping (entity_type,uuid_id,legacy_id) OVERRIDING SYSTEM VALUE VALUES ($1,$2::uuid,$3) ON CONFLICT DO NOTHING`)).
		WithArgs("review", event.AggregateID, int64(51689715)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`WITH moved AS (
		UPDATE reviews
		SET review_id = $1
		WHERE review_id = $2
		  AND NOT EXISTS (SELECT 1 FROM reviews WHERE review_id = $1)
		RETURNING review_id
	)
	DELETE FROM reviews
	WHERE review_id = $2
	  AND EXISTS (SELECT 1 FROM reviews WHERE review_id = $1)`)).
		WithArgs(int64(51689715), int64(51689965)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE migration_fallback_operations
			SET uuid_id=$2,status='completed',updated_at=NOW()
		WHERE command_id=$1 AND aggregate_type=$3 AND status IN ('pending','published','retrying')`)).
		WithArgs(event.CommandID, event.AggregateID, "review").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta(`UPDATE migration_fallback_outbox
		SET status='published', published_at=COALESCE(published_at, NOW()), last_error=''
		WHERE (command_id=$1 OR command_id=(SELECT command_id FROM migration_fallback_operations WHERE correlation_id=$2 LIMIT 1))
		AND status IN ('pending','retrying')`)).
		WithArgs(event.CommandID, "").WillReturnResult(sqlmock.NewResult(0, 1))

	if err := c.bindFallbackMapping(context.Background(), tx, event); err != nil {
		t.Fatalf("bind fallback mapping: %v", err)
	}
	mock.ExpectRollback()
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
