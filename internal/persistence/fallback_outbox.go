package persistence

import (
	"context"
	"fmt"
)

// MarkFallbackCaptureFailure closes a pre-captured intent when the monolith
// route did not accept the write, preventing a failed request from publishing.
func (s *Store) MarkFallbackCaptureFailure(ctx context.Context, commandID string, cause error) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("fallback outbox store is unavailable")
	}
	message := "fallback route rejected write"
	if cause != nil {
		message = cause.Error()
	}
	_, err := s.ExecContext(ctx, `UPDATE migration_fallback_operations SET status='failed',last_error=$2,updated_at=NOW() WHERE command_id=$1 AND status='capturing'`, commandID, message)
	return err
}
