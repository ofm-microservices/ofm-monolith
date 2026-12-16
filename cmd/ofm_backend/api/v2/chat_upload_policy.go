package v2

import "strings"

// shouldUseInternalMigrationUploadURL selects the internal upload route only
// for guarded recovery work that explicitly suppresses external side effects.
// A gateway replay is still a live user request and must return a usable
// presigned object-storage URL.
func shouldUseInternalMigrationUploadURL(recoveryLoopGuard, skipExternalSideEffects string) bool {
	return strings.EqualFold(strings.TrimSpace(recoveryLoopGuard), "true") &&
		strings.EqualFold(strings.TrimSpace(skipExternalSideEffects), "true")
}
