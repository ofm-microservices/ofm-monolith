package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
)

// ProjectionIdentityResolver resolves canonical UUIDs to numeric identifiers
// only for legacy projection tables that still require numeric keys.
type ProjectionIdentityResolver struct{ tx *sqlx.Tx }

// AllocateNumericID reserves the next legacy identifier inside the current
// projection transaction.
func AllocateNumericID(ctx context.Context, tx *sqlx.Tx) (int64, error) {
	if tx == nil {
		return 0, fmt.Errorf("numeric ID transaction is nil")
	}
	var id int64
	if err := tx.GetContext(ctx, &id, `SELECT nextval('migration_id_mapping_legacy_id_seq')`); err != nil {
		return 0, fmt.Errorf("allocate numeric ID: %w", err)
	}
	return id, nil
}

// AllocateMappedNumericID allocates an entity ID and persists its UUIDv7
// mapping atomically with the caller's transaction.
func AllocateMappedNumericID(ctx context.Context, tx *sqlx.Tx, entityType string) (int64, string, error) {
	if tx == nil {
		return 0, "", fmt.Errorf("numeric ID transaction is nil")
	}
	external, err := uuid.NewV7()
	if err != nil {
		return 0, "", fmt.Errorf("allocate mapped %s UUID: %w", entityType, err)
	}
	var id int64
	if err := tx.GetContext(ctx, &id, `INSERT INTO migration_id_mapping (entity_type, uuid_id) VALUES ($1,$2) RETURNING legacy_id`, entityType, external); err != nil {
		return 0, "", fmt.Errorf("allocate mapped %s ID: %w", entityType, err)
	}
	return id, external.String(), nil
}

// NewProjectionIdentityResolver binds the resolver to the projection transaction.
func NewProjectionIdentityResolver(tx *sqlx.Tx) (*ProjectionIdentityResolver, error) {
	if tx == nil {
		return nil, fmt.Errorf("projection identity transaction is nil")
	}
	return &ProjectionIdentityResolver{tx: tx}, nil
}

// EnsureCanonicalIdentity records a UUID-backed aggregate in the identity
// registry without changing the UUID primary key used by the projection table.
func (r *ProjectionIdentityResolver) EnsureCanonicalIdentity(ctx context.Context, entityType, uuidID string) (int64, error) {
	if _, err := uuid.Parse(uuidID); err != nil {
		return 0, fmt.Errorf("canonical projection identity is not a UUID: %w", err)
	}
	return r.ResolveOrCreate(ctx, entityType, uuidID)
}

// ResolveOrCreate atomically returns the stable numeric ID for a canonical UUID.
func (r *ProjectionIdentityResolver) ResolveOrCreate(ctx context.Context, entityType, uuidID string) (int64, error) {
	if entityType == "" || uuidID == "" {
		return 0, fmt.Errorf("projection identity requires entity type and UUID")
	}
	if entityType == "question" {
		var id int64
		err := r.tx.GetContext(ctx, &id, `SELECT m.legacy_id FROM migration_id_mapping m JOIN service_questions q ON q.question_id=m.legacy_id WHERE m.entity_type='gig' AND m.uuid_id=$1::uuid LIMIT 1`, uuidID)
		if err == nil {
			return id, nil
		}
		if err != sql.ErrNoRows {
			return 0, fmt.Errorf("read fallback question identity: %w", err)
		}
	}
	var id int64
	err := r.tx.GetContext(ctx, &id, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid`, entityType, uuidID)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, fmt.Errorf("read projection identity mapping: %w", err)
	}
	// Several projection consumers may observe the same not-yet-mapped UUID
	// concurrently. Lock only the create path: taking this transaction-scoped
	// lock for already mapped users/gigs serialized unrelated projection events
	// that shared popular identities for the lifetime of each projection.
	if _, err := r.tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, entityType+":"+uuidID); err != nil {
		return 0, fmt.Errorf("lock projection identity mapping: %w", err)
	}
	if entityType == "question" {
		err := r.tx.GetContext(ctx, &id, `SELECT m.legacy_id FROM migration_id_mapping m JOIN service_questions q ON q.question_id=m.legacy_id WHERE m.entity_type='gig' AND m.uuid_id=$1::uuid LIMIT 1`, uuidID)
		if err == nil {
			return id, nil
		}
		if err != sql.ErrNoRows {
			return 0, fmt.Errorf("read fallback question identity: %w", err)
		}
	}
	err = r.tx.GetContext(ctx, &id, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid`, entityType, uuidID)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, fmt.Errorf("recheck projection identity mapping: %w", err)
	}
	if _, err := r.tx.ExecContext(ctx, `
		INSERT INTO migration_id_mapping (entity_type, uuid_id)
		VALUES ($1, $2::uuid)
		ON CONFLICT (entity_type, uuid_id) DO NOTHING`, entityType, uuidID); err != nil {
		return 0, fmt.Errorf("create projection identity mapping: %w", err)
	}
	if err := r.tx.GetContext(ctx, &id, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid`, entityType, uuidID); err != nil {
		return 0, fmt.Errorf("read projection identity mapping: %w", err)
	}
	return id, nil
}

// ResolveExternalID accepts either an already-normalized numeric identifier or
// a service UUID. Kafka projections use this boundary so repositories only ever
// receive numeric values, while the UUID remains exclusively in the mapping.
func (r *ProjectionIdentityResolver) ResolveExternalID(ctx context.Context, entityType, value string) (int64, error) {
	if value == "" {
		return 0, fmt.Errorf("projection identity value is empty")
	}
	if strings.Trim(value, "0123456789") == "" {
		numeric, err := strconv.ParseInt(value, 10, 64)
		if err != nil || numeric <= 0 {
			return 0, fmt.Errorf("projection numeric identity is invalid: %q", value)
		}
		return numeric, nil
	}
	return r.ResolveOrCreate(ctx, entityType, value)
}

// ResolveUUID returns the external service identifier for a numeric legacy ID.
// It is used at the HTTP response boundary; entity tables never store this
// value.
func (r *ProjectionIdentityResolver) ResolveUUID(ctx context.Context, entityType string, legacyID int64) (string, error) {
	var value string
	if err := r.tx.GetContext(ctx, &value, `SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2`, entityType, legacyID); err != nil {
		return "", fmt.Errorf("read reverse projection identity mapping: %w", err)
	}
	return value, nil
}
