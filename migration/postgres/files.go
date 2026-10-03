// Package postgres contains the versioned PostgreSQL schema migrations used by
// the monolith runtime and its clean-bootstrap integration tests.
package postgres

import "embed"

// Files exposes only forward migrations to the runtime migration runner.
// Down migrations remain available on disk for operator-controlled rollback.
//
//go:embed *.up.sql
var Files embed.FS
