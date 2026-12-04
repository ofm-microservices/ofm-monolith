package migration

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"ofm_backend/internal/persistence"
)

// markFallbackCompletion closes a non-identity recovery operation. Such
// writes (for example onboarding state updates) legitimately return no
// service-owned UUID, but still require an exactly-once completion marker.
func (c *Consumer) markFallbackCompletion(ctx context.Context, tx *sqlx.Tx, event events.Envelope) error {
	if event.CommandID == "" && event.CorrelationID == "" {
		return fmt.Errorf("recovery completion has no command or correlation ID")
	}
	result, err := tx.ExecContext(ctx, `UPDATE migration_fallback_operations
		SET status='completed', updated_at=NOW()
		WHERE (command_id=$1 OR correlation_id=$2)
		  AND status IN ('capturing','pending','published','retrying')`, event.CommandID, event.CorrelationID)
	if err != nil {
		return fmt.Errorf("complete fallback operation: %w", err)
	}
	if affected, err := result.RowsAffected(); err != nil {
		return err
	} else if affected == 0 {
		// Idempotent replay is successful: a prior completion may already have
		// closed the operation, or the operation may have been garbage-collected.
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE migration_fallback_outbox
		SET status='published', published_at=COALESCE(published_at, NOW()), last_error=''
		WHERE command_id=$1 AND status IN ('pending','retrying')`, event.CommandID); err != nil {
		return fmt.Errorf("complete fallback outbox: %w", err)
	}
	return nil
}

// bindFallbackMapping links a service-created UUID to a fallback operation.
// It never writes a business projection row.
func (c *Consumer) bindFallbackMapping(ctx context.Context, tx *sqlx.Tx, event events.Envelope) error {
	if event.AggregateID == "" || event.AggregateType == "" {
		return nil
	}
	identityID := eventIdentityID(event)
	if _, err := uuid.Parse(identityID); err != nil {
		return nil
	}
	resolver, err := persistence.NewProjectionIdentityResolver(tx)
	if err != nil {
		return err
	}
	entity := entityType(event.AggregateType, event.EventType)
	var reserved sql.NullInt64
	bindCommandID := ""
	lookupReserved := func(column, value string) error {
		if value == "" {
			return nil
		}
		var matched struct {
			LegacyID  int64  `db:"legacy_id"`
			CommandID string `db:"command_id"`
		}
		query := fmt.Sprintf(`SELECT legacy_id,command_id FROM migration_fallback_operations WHERE %s=$1 AND aggregate_type=$2 AND legacy_id IS NOT NULL ORDER BY created_at LIMIT 1`, column)
		if err := tx.GetContext(ctx, &matched, query, value, entity); err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("find reserved fallback ID: %w", err)
		}
		if matched.LegacyID != 0 {
			reserved.Int64, reserved.Valid, bindCommandID = matched.LegacyID, true, matched.CommandID
		}
		return nil
	}
	// Completion events carry the exact command ID. Prefer it over correlation
	// matching so retries or reused correlations can never bind another
	// fallback reservation to this UUID.
	if err := lookupReserved("command_id", event.CommandID); err != nil {
		return err
	}
	if !reserved.Valid {
		if err := lookupReserved("correlation_id", event.CorrelationID); err != nil {
			return err
		}
	}
	// Debezium CDC records do not carry Kafka command headers. Only legacy
	// operations created without correlation metadata may use the narrow time
	// reconciliation below. Recovery commands always have an explicit
	// correlation/idempotency key; guessing those by time can bind an unrelated
	// UUID to the wrong numeric identity.
	if !reserved.Valid && event.CorrelationID == "" {
		var candidate struct {
			LegacyID  int64  `db:"legacy_id"`
			CommandID string `db:"command_id"`
		}
		var candidates []struct {
			LegacyID  int64  `db:"legacy_id"`
			CommandID string `db:"command_id"`
		}
		if err := tx.SelectContext(ctx, &candidates, `SELECT legacy_id,command_id
			FROM migration_fallback_operations
			WHERE aggregate_type=$1 AND legacy_id IS NOT NULL AND uuid_id IS NULL
			  AND (correlation_id IS NULL OR correlation_id='')
			  AND status IN ('pending','published','retrying')
			  AND created_at BETWEEN COALESCE($2::timestamptz,NOW()) - INTERVAL '2 minutes'
			                    AND COALESCE($2::timestamptz,NOW()) + INTERVAL '2 minutes'`, entity, event.OccurredAt); err != nil {
			return fmt.Errorf("find time-correlated fallback ID: %w", err)
		}
		if len(candidates) == 1 {
			candidate = candidates[0]
			reserved.Int64 = candidate.LegacyID
			reserved.Valid = true
			bindCommandID = candidate.CommandID
		}
	}
	// A recovery completion is authoritative only for a fallback operation
	// that reserved a numeric identity. Never allocate a fresh legacy ID for a
	// completion that arrived without a matching fallback command. Non-create
	// recovery commands do not reserve an identity, but their exact outbox row
	// still has to be closed.
	if event.EventType == "migration.recovery.completed" && !reserved.Valid {
		return c.markFallbackCompletion(ctx, tx, event)
	}
	var legacyID int64
	if reserved.Valid {
		legacyID = reserved.Int64
		// CDC and the recovery completion are independent Kafka flows. Serialize
		// claims for the reserved numeric identity so a provisional CDC mapping
		// cannot race the authoritative fallback mapping.
		lockKey := entity + ":" + strconv.FormatInt(legacyID, 10)
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
			return fmt.Errorf("lock reserved fallback ID: %w", err)
		}
		var currentUUID string
		err = tx.GetContext(ctx, &currentUUID, `SELECT uuid_id::text FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2 FOR UPDATE`, entity, legacyID)
		if err != nil && err != sql.ErrNoRows {
			return fmt.Errorf("inspect reserved fallback ID: %w", err)
		}
		if err == nil && currentUUID == identityID {
			// The fallback capture may already have inserted the provisional
			// mapping with the same UUID and reserved legacy ID. It is already
			// the authoritative mapping for this recovery operation; keep it.
			// Deleting it here would make completion remove the only mapping.
			reserved.Valid = true
		} else if err == nil {
			// The only expected conflict is a provisional CDC identity. The
			// completion owns the reserved ID, so remove that provisional row
			// before claiming it. The transaction lock makes this replacement
			// safe against concurrent projection consumers.
			if _, err = tx.ExecContext(ctx, `DELETE FROM migration_id_mapping WHERE entity_type=$1 AND legacy_id=$2`, entity, legacyID); err != nil {
				return fmt.Errorf("remove conflicting provisional fallback ID: %w", err)
			}
		}
		// A CDC event may win the race and create a provisional sequence ID
		// before the recovery completion arrives. The completion event owns the
		// reserved identity, so replace that provisional value atomically.
		// legacy_id is GENERATED ALWAYS AS IDENTITY and PostgreSQL rejects an
		// UPDATE of that column. Replace the provisional UUID row inside this
		// transaction so the reserved fallback ID remains authoritative.
		if currentUUID != identityID {
			var provisionalID sql.NullInt64
			if err = tx.GetContext(ctx, &provisionalID, `SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid FOR UPDATE`, entity, identityID); err != nil && err != sql.ErrNoRows {
				return fmt.Errorf("read provisional fallback identity: %w", err)
			}
			if _, err = tx.ExecContext(ctx, `DELETE FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid`, entity, identityID); err != nil {
				return fmt.Errorf("remove provisional fallback ID: %w", err)
			}
			// CDC and recovery completion can race for the same UUID. The
			// legacy-id lock prevents competing owners of the numeric ID, while
			// this idempotent conflict clause makes a replay safe when the UUID
			// mapping was committed by the other projector just before us.
			if _, err = tx.ExecContext(ctx, `INSERT INTO migration_id_mapping (entity_type,uuid_id,legacy_id) OVERRIDING SYSTEM VALUE VALUES ($1,$2::uuid,$3) ON CONFLICT DO NOTHING`, entity, identityID, legacyID); err != nil {
				return fmt.Errorf("bind reserved fallback ID: %w", err)
			}
			if entity == "review" && provisionalID.Valid {
				repo := persistence.NewReviewRepositoryWithExecutor(tx)
				if err = repo.RekeyProjectionID(ctx, tx, provisionalID.Int64, legacyID); err != nil {
					return err
				}
			}
		}
	} else {
		// A recovery operation may be waiting for the explicit completion event
		// from Gateway. Do not allocate a generic identity for this CDC row
		// first: completion can arrive after CDC and must still claim the
		// reserved numeric ID deterministically.
		if event.CorrelationID == "" {
			var waiting int
			if err := tx.GetContext(ctx, &waiting, `SELECT COUNT(*) FROM migration_fallback_operations
				WHERE aggregate_type=$1 AND uuid_id IS NULL AND legacy_id IS NOT NULL
				  AND correlation_id IS NOT NULL AND correlation_id<>''
				  AND status IN ('pending','published','retrying')`, entity); err != nil {
				return fmt.Errorf("check pending recovery identity: %w", err)
			}
			if waiting > 0 {
				return nil
			}
		}
		legacyID, err = resolver.ResolveOrCreate(ctx, entity, identityID)
	}
	if err != nil {
		return err
	}
	if event.CorrelationID == "" && bindCommandID == "" {
		return nil
	}
	if event.CorrelationID != "" {
		_, err = tx.ExecContext(ctx, `UPDATE migration_fallback_operations
			SET uuid_id=$2,status='completed',updated_at=NOW()
		WHERE correlation_id=$1 AND aggregate_type=$3 AND status IN ('pending','published','retrying')`, event.CorrelationID, identityID, entity)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE migration_fallback_operations
			SET uuid_id=$2,status='completed',updated_at=NOW()
			WHERE command_id=$1 AND aggregate_type=$3 AND status IN ('pending','published','retrying')`, bindCommandID, identityID, entity)
	}
	if err != nil {
		return fmt.Errorf("update fallback operation mapping: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE migration_fallback_outbox
		SET status='published', published_at=COALESCE(published_at, NOW()), last_error=''
		WHERE (command_id=$1 OR command_id=(SELECT command_id FROM migration_fallback_operations WHERE correlation_id=$2 LIMIT 1))
		AND status IN ('pending','retrying')`, bindCommandID, event.CorrelationID); err != nil {
		return fmt.Errorf("complete fallback outbox mapping: %w", err)
	}
	return nil
}
