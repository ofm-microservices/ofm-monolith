package persistence

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestReviewProjectionRekeysWhenFallbackMappingChanges(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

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
		WithArgs(int64(51689715), int64(51689965)).
		WillReturnResult(sqlmock.NewResult(0, 1))

	repo := NewReviewRepositoryWithExecutor(db)
	if err := repo.RekeyProjectionID(context.Background(), db, 51689965, 51689715); err != nil {
		t.Fatalf("rekey review projection: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
