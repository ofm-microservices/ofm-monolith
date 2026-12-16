package persistence

import "errors"

var (
	// ErrNilDatabase reports a transaction request without a configured PostgreSQL handle.
	ErrNilDatabase = errors.New("database is nil")
	errRegistrationIdentityNotPromotable = errors.New("registration identity is not a matching provisional projection")
	// ErrFallbackGigNotPublished indicates the monolith projection has not caught
	// up with the published gig required to accept an order fallback.
	ErrFallbackGigNotPublished = errors.New("fallback gig projection is not published")
)
