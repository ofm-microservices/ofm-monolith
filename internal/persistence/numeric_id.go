package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
)

// NumericIDResolver is the storage boundary for legacy numeric identifiers.
// External UUIDv7 values are resolved only through migration_id_mapping.
type NumericIDResolver struct{ db *sqlx.DB }

// NumericIDMapping is a resolved identity used by HTTP boundary adapters.
type NumericIDMapping struct {
	EntityType string `db:"entity_type"`
	UUIDID     string `db:"uuid_id"`
	LegacyID   int64  `db:"legacy_id"`
}

// ReserveFallbackIdentity allocates a numeric sequence value before a
// fallback route executes. The value is consumed by the request-scoped
// fallback metadata when the route creates its primary entity.
func (s *Store) ReserveFallbackIdentity(ctx context.Context) (int64, error) {
	if s == nil || s.db == nil {
		return 0, fmt.Errorf("numeric ID store is unavailable")
	}
	var id int64
	if err := s.GetContext(ctx, &id, `SELECT nextval('migration_id_mapping_legacy_id_seq')`); err != nil {
		return 0, fmt.Errorf("reserve fallback numeric ID: %w", err)
	}
	return id, nil
}

// ReserveFallbackIdentityTx reserves a numeric identity inside the caller's
// transaction. The reservation is therefore committed or rolled back with
// the pending fallback operation that owns it.
func (s *Store) ReserveFallbackIdentityTx(ctx context.Context, tx *sqlx.Tx) (int64, error) {
	if tx == nil {
		return 0, fmt.Errorf("fallback identity transaction is nil")
	}
	var id int64
	if err := tx.GetContext(ctx, &id, `SELECT nextval('migration_id_mapping_legacy_id_seq')`); err != nil {
		return 0, fmt.Errorf("reserve fallback numeric ID: %w", err)
	}
	return id, nil
}

// IdentityRef describes an external identifier and its owning bounded
// context. An empty entity type means the boundary must accept any unique
// mapping for that UUID.
type IdentityRef struct {
	Value      string
	EntityType string
}

// NewNumericIDResolver creates a resolver backed by the Monolith database.
func NewNumericIDResolver(db *sqlx.DB) (*NumericIDResolver, error) {
	if db == nil {
		return nil, fmt.Errorf("numeric ID database is nil")
	}
	return &NumericIDResolver{db: db}, nil
}

// CreateIdentity allocates a numeric ID and records the external UUID in the
// sole identity mapping table. The UUID is never written to an entity table.
func (r *NumericIDResolver) CreateIdentity(ctx context.Context, entityType string) (int64, string, error) {
	// Fallback handlers bind their transaction to the request context. Use it
	// for identity allocation as well; otherwise a legacy handler can commit an
	// ID allocation outside the durable fallback outbox transaction.
	var getter interface {
		GetContext(context.Context, interface{}, string, ...interface{}) error
		ExecContext(context.Context, string, ...interface{}) (sql.Result, error)
	} = r.db
	if state, ok := TransactionFromContext(ctx); ok {
		getter = state.Tx
	}
	if metadata, ok := events.FallbackMetadataFromContext(ctx); ok {
		var id int64
		if len(metadata.ReservedIDs) > 0 {
			id = metadata.ReservedIDs[0]
			metadata.ReservedIDs = metadata.ReservedIDs[1:]
			metadata.LegacyIDs = append(metadata.LegacyIDs, id)
			var existing string
			if err := getter.GetContext(ctx, &existing, `SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2`, entityType, id); err == nil {
				return id, existing, nil
			}
			external := uuid.Nil
			if metadata.ReservedUUIDs != nil {
				reserved := strings.TrimSpace(metadata.ReservedUUIDs[entityType])
				if reserved == "" {
					reserved = strings.TrimSpace(metadata.ReservedUUIDs[identityAggregateType(entityType)])
				}
				if reserved != "" {
					parsed, parseErr := uuid.Parse(reserved)
					if parseErr != nil {
						return 0, "", fmt.Errorf("parse fallback %s UUID: %w", entityType, parseErr)
					}
					external = parsed
				}
			}
			if external == uuid.Nil {
				var uuidErr error
				external, uuidErr = uuid.NewV7()
				if uuidErr != nil {
					return 0, "", fmt.Errorf("create fallback %s UUID: %w", entityType, uuidErr)
				}
			}
			if _, err := getter.ExecContext(ctx, `INSERT INTO migration_id_mapping (entity_type,uuid_id,legacy_id) OVERRIDING SYSTEM VALUE VALUES ($1,$2::uuid,$3) ON CONFLICT DO NOTHING`, entityType, external, id); err != nil {
				return 0, "", fmt.Errorf("store fallback %s mapping: %w", entityType, err)
			}
			return id, external.String(), nil
		}
		if err := getter.GetContext(ctx, &id, `SELECT nextval('migration_id_mapping_legacy_id_seq')`); err != nil {
			return 0, "", fmt.Errorf("allocate fallback numeric ID: %w", err)
		}
		metadata.LegacyIDs = append(metadata.LegacyIDs, id)
		return id, "", nil
	}
	external, err := uuid.NewV7()
	if err != nil {
		return 0, "", fmt.Errorf("create %s UUID: %w", entityType, err)
	}
	var id int64
	if err := getter.GetContext(ctx, &id, `
		INSERT INTO migration_id_mapping (entity_type, uuid_id)
		VALUES ($1,$2)
		RETURNING legacy_id`, entityType, external); err != nil {
		return 0, "", fmt.Errorf("create %s identity: %w", entityType, err)
	}
	return id, external.String(), nil
}

func identityAggregateType(entityType string) string {
	switch entityType {
	case "chat_message":
		return "chat"
	case "payment_intent", "payment_release":
		return "payment"
	case "signup_session", "client", "refresh_token":
		return "auth"
	default:
		return entityType
	}
}

// ResolveOrCreate resolves an external UUID or creates its stable numeric ID.
func (r *NumericIDResolver) ResolveOrCreate(ctx context.Context, entityType, external string) (int64, error) {
	var id int64
	var getter interface {
		GetContext(context.Context, interface{}, string, ...interface{}) error
	} = r.db
	if state, ok := TransactionFromContext(ctx); ok {
		getter = state.Tx
	}
	if err := getter.GetContext(ctx, &id, `
		INSERT INTO migration_id_mapping (entity_type, uuid_id) VALUES ($1,$2::uuid)
		ON CONFLICT (entity_type, uuid_id) DO UPDATE SET entity_type=EXCLUDED.entity_type
		RETURNING legacy_id`, entityType, external); err != nil {
		return 0, fmt.Errorf("resolve or create %s identity: %w", entityType, err)
	}
	return id, nil
}

// Resolve accepts a numeric ID directly or resolves a UUIDv7 from the mapping.
func (r *NumericIDResolver) Resolve(ctx context.Context, entityType, value string) (int64, error) {
	if id, err := strconv.ParseInt(value, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	var id int64
	var getter interface {
		GetContext(context.Context, interface{}, string, ...interface{}) error
	} = r.db
	if state, ok := TransactionFromContext(ctx); ok {
		getter = state.Tx
	}
	if err := getter.GetContext(ctx, &id, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid`, entityType, value); err != nil {
		return 0, fmt.Errorf("resolve %s ID: %w", entityType, err)
	}
	return id, nil
}

// ResolveAny resolves a UUIDv7 without requiring the HTTP boundary to know
// which entity route will consume the identifier.
func (r *NumericIDResolver) ResolveAny(ctx context.Context, value string) (int64, error) {
	var id int64
	if err := r.db.GetContext(ctx, &id, `SELECT legacy_id FROM migration_id_mapping WHERE uuid_id=$1::uuid LIMIT 1`, value); err != nil {
		return 0, fmt.Errorf("resolve external ID: %w", err)
	}
	return id, nil
}

// ResolveBatch resolves all supplied external UUIDs with one database query.
// The caller must deduplicate values before calling this method. Numeric
// values are intentionally excluded because they do not require a lookup.
func (r *NumericIDResolver) ResolveBatch(ctx context.Context, values []string) (map[string]int64, error) {
	result := make(map[string]int64, len(values))
	if len(values) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(values))
	args := make([]any, len(values))
	for i, value := range values {
		placeholders[i] = fmt.Sprintf("$%d::uuid", i+1)
		args[i] = value
	}
	var rows []NumericIDMapping
	query := `SELECT entity_type, uuid_id::text AS uuid_id, legacy_id FROM migration_id_mapping WHERE uuid_id IN (` + strings.Join(placeholders, ",") + `)`
	var selector interface {
		SelectContext(context.Context, interface{}, string, ...interface{}) error
	} = r.db
	if state, ok := TransactionFromContext(ctx); ok {
		selector = state.Tx
	}
	if err := selector.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("resolve external IDs in batch: %w", err)
	}
	for _, row := range rows {
		result[strings.ToLower(row.UUIDID)] = row.LegacyID
	}
	return result, nil
}

// ResolveBatchTyped resolves typed and untyped references with one SELECT.
// Rows are filtered against the requested entity type in memory, while the
// SQL query remains one batch for the complete HTTP request.
func (r *NumericIDResolver) ResolveBatchTyped(ctx context.Context, refs []IdentityRef) (map[string]int64, error) {
	values := make([]string, 0, len(refs))
	seen := make(map[string]struct{})
	for _, ref := range refs {
		value := strings.ToLower(ref.Value)
		if _, ok := seen[value]; !ok {
			seen[value] = struct{}{}
			values = append(values, value)
		}
	}
	rows, err := r.ResolveBatchRows(ctx, values)
	if err != nil {
		return nil, err
	}
	byUUID := make(map[string][]NumericIDMapping)
	for _, row := range rows {
		byUUID[strings.ToLower(row.UUIDID)] = append(byUUID[strings.ToLower(row.UUIDID)], row)
	}
	result := make(map[string]int64, len(refs))
	for _, ref := range refs {
		matches := byUUID[strings.ToLower(ref.Value)]
		if ref.EntityType == "" {
			if len(matches) == 1 {
				result[identityRefKey(ref)] = matches[0].LegacyID
			}
			continue
		}
		for _, row := range matches {
			if row.EntityType == ref.EntityType {
				result[identityRefKey(ref)] = row.LegacyID
				break
			}
		}
	}
	if err := r.resolveFallbackQuestionMappings(ctx, refs, result); err != nil {
		return nil, err
	}
	return result, nil
}

// resolveFallbackQuestionMappings preserves the numeric question identities
// already used by legacy gig rows when fallback order creation snapshots those
// questions before their canonical CDC projection arrives.
func (r *NumericIDResolver) resolveFallbackQuestionMappings(ctx context.Context, refs []IdentityRef, result map[string]int64) error {
	values := make([]string, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if ref.EntityType != "question" {
			continue
		}
		value := strings.ToLower(ref.Value)
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		values = append(values, value)
	}
	if len(values) == 0 {
		return nil
	}
	placeholders := make([]string, len(values))
	args := make([]any, len(values))
	for i, value := range values {
		placeholders[i] = fmt.Sprintf("$%d::uuid", i+1)
		args[i] = value
	}
	var rows []NumericIDMapping
	query := `SELECT m.entity_type, m.uuid_id::text AS uuid_id, m.legacy_id FROM migration_id_mapping m JOIN service_questions q ON q.question_id=m.legacy_id WHERE m.entity_type='gig' AND m.uuid_id IN (` + strings.Join(placeholders, ",") + `)`
	var selector interface {
		SelectContext(context.Context, interface{}, string, ...interface{}) error
	} = r.db
	if state, ok := TransactionFromContext(ctx); ok {
		selector = state.Tx
	}
	if err := selector.SelectContext(ctx, &rows, query, args...); err != nil {
		return fmt.Errorf("resolve fallback gig question identities: %w", err)
	}
	for _, row := range rows {
		result[identityRefKey(IdentityRef{EntityType: "question", Value: strings.ToLower(row.UUIDID)})] = row.LegacyID
	}
	return nil
}

func (r *NumericIDResolver) ResolveBatchRows(ctx context.Context, values []string) ([]NumericIDMapping, error) {
	if len(values) == 0 {
		return nil, nil
	}
	placeholders := make([]string, len(values))
	args := make([]any, len(values))
	for i, value := range values {
		placeholders[i] = fmt.Sprintf("$%d::uuid", i+1)
		args[i] = value
	}
	var rows []NumericIDMapping
	query := `SELECT entity_type, uuid_id::text AS uuid_id, legacy_id FROM migration_id_mapping WHERE uuid_id IN (` + strings.Join(placeholders, ",") + `)`
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("resolve external IDs in batch: %w", err)
	}
	return rows, nil
}

func identityRefKey(ref IdentityRef) string {
	return ref.EntityType + "\x00" + strings.ToLower(ref.Value)
}

// External returns the UUIDv7 mapped to a numeric ID for an API response.
func (r *NumericIDResolver) External(ctx context.Context, entityType string, id int64) (string, error) {
	var value string
	var getter interface {
		GetContext(context.Context, interface{}, string, ...interface{}) error
	} = r.db
	if state, ok := TransactionFromContext(ctx); ok {
		getter = state.Tx
	}
	if err := getter.GetContext(ctx, &value, `SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2`, entityType, id); err != nil {
		return "", fmt.Errorf("reverse-resolve %s ID: %w", entityType, err)
	}
	return value, nil
}

// ExternalPrincipal normalizes a legacy numeric user principal to the UUID
// expected by service-owned recovery consumers, leaving nonnumeric principals
// unchanged for compatibility with existing UUID and username tokens.
func (r *NumericIDResolver) ExternalPrincipal(ctx context.Context, principal string) (string, error) {
	value := strings.TrimSpace(principal)
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return value, nil
	}
	return r.External(ctx, "user", id)
}

// ExternalAny performs reverse lookup for response fields whose entity type is
// known only after serialization. Legacy IDs are globally allocated, so the
// mapping remains unambiguous.
func (r *NumericIDResolver) ExternalAny(ctx context.Context, id int64) (string, error) {
	var value string
	var getter interface {
		GetContext(context.Context, interface{}, string, ...interface{}) error
	} = r.db
	if state, ok := TransactionFromContext(ctx); ok {
		getter = state.Tx
	}
	if err := getter.GetContext(ctx, &value, `SELECT uuid_id::text FROM migration_id_mapping WHERE legacy_id=$1 LIMIT 1`, id); err != nil {
		return "", fmt.Errorf("reverse-resolve external ID: %w", err)
	}
	return value, nil
}

// ExternalBatch reverse-resolves numeric IDs with one database query.
func (r *NumericIDResolver) ExternalBatch(ctx context.Context, ids []int64) (map[int64]string, error) {
	result := make(map[int64]string, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
		args[i] = id
	}
	var rows []struct {
		ID   int64  `db:"legacy_id"`
		UUID string `db:"uuid_id"`
	}
	query := `SELECT legacy_id, uuid_id::text AS uuid_id FROM migration_id_mapping WHERE legacy_id IN (` + strings.Join(placeholders, ",") + `)`
	if err := r.db.SelectContext(ctx, &rows, query, args...); err != nil {
		return nil, fmt.Errorf("reverse-resolve IDs in batch: %w", err)
	}
	for _, row := range rows {
		result[row.ID] = row.UUID
	}
	return result, nil
}
