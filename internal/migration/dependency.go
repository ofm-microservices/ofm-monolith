package migration

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

// DependencyMissingError marks a projection failure caused by event ordering,
// rather than by an invalid event or an unavailable database.
type DependencyMissingError struct{ Cause error }

func (e *DependencyMissingError) Error() string {
	return fmt.Sprintf("projection dependency is not available: %v", e.Cause)
}
func (e *DependencyMissingError) Unwrap() error { return e.Cause }

func isDependencyFailure(err error) bool {
	if errors.Is(err, sql.ErrNoRows) {
		// A dependent projection can arrive before the row it references. Park
		// it for the pending-projection worker instead of retrying in the Kafka
		// partition and holding later events behind it.
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23503"
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "foreign key") || strings.Contains(text, "violates foreign-key")
}

// DeferredProjectionError tells the Kafka loop that the event was durably
// parked for later dependency-aware replay and should not be retried in place.
type DeferredProjectionError struct{ EventID string }

func (e *DeferredProjectionError) Error() string {
	return "projection deferred until dependency is available: " + e.EventID
}
