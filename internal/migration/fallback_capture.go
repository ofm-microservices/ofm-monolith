package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"ofm_backend/internal/persistence"
)

const fallbackRecoveryPrincipalLocalKey = "migration.fallback.recovery_principal_id"

// FallbackCapture records a write that was accepted by the monolith after the
// gateway failed to reach a gRPC owner. It is intentionally opt-in through
// X-Command-ID so ordinary legacy traffic never becomes a recovery command.
// The route handlers remain responsible for the local business write.
func FallbackCapture(store *persistence.Store, topic string) fiber.Handler {
	return func(ctx *fiber.Ctx) error {
		// The gateway gives fallback writes only a bounded amount of time. If a
		// legacy handler blocks inside a database call, waiting for ctx.Next to
		// return is too late: the transaction would remain idle in PostgreSQL
		// and consume a pool slot. Roll the transaction back independently of
		// handler completion; the handler will then fail instead of leaking a
		// connection.
		commandID := strings.TrimSpace(ctx.Get("X-Command-ID"))
		txState, _ := ctx.Locals("migration.fallback.tx_state").(*persistence.TransactionState)
		if commandID != "" {
			// NumericIDBoundary may replace ctx.Body() before the legacy handler
			// returns. Recovery commands must replay the public UUID contract to
			// microservices, so retain an immutable copy before routing continues.
			if _, exists := ctx.Locals("migration.fallback.original_payload").([]byte); !exists {
				originalPayload := append([]byte(nil), ctx.Body()...)
				if len(originalPayload) == 0 {
					originalPayload = []byte(`{}`)
				}
				ctx.Locals("migration.fallback.original_payload", originalPayload)
			}
			correlationID := strings.TrimSpace(ctx.Get("X-Correlation-ID"))
			if correlationID == "" {
				correlationID = commandID
			}
			idempotencyKey := strings.TrimSpace(ctx.Get("Idempotency-Key"))
			if idempotencyKey == "" {
				idempotencyKey = commandID
			}
			metadataState := &events.FallbackMetadata{CommandID: commandID, CorrelationID: correlationID, IdempotencyKey: idempotencyKey}
			events.SetFallbackMetadata(ctx.Context(), metadataState)
			// fasthttp user values are visible through the carrier, but not through
			// Fiber's standard UserContext. Bind the same mutable metadata object to
			// both so repositories and identity allocation use the request tx.
			ctx.SetUserContext(context.WithValue(ctx.UserContext(), "ofm.fallback.metadata", metadataState))
			// NumericIDBoundary may restart routing after replacing UUIDs in the
			// path. The outer middleware has already prepared the transaction;
			// do not create a second transaction on that restarted pass.
			_, transactionPrepared := persistence.TransactionFromContext(ctx.Context())
			transactionPrepared = transactionPrepared || txState != nil
			if txState != nil {
				// NumericIDBoundary may restart routing after rewriting the legacy
				// path. Fiber locals survive that restart, while UserContext may be
				// reconstructed; restore the same transaction before the handler runs.
				ctx.SetUserContext(persistence.WithTransaction(ctx.UserContext(), txState))
				persistence.BindTransactionCarrier(ctx.Context(), txState)
			}
			if store != nil && isFallbackWrite(ctx) && !transactionPrepared {
				aggregateType := aggregateTypeFromPath(ctx.Path())
				// Open the transaction before any fallback-specific prerequisite
				// materialization. Chat bootstrap and the business handler must not
				// use a second connection that waits on this transaction.
				prepareTx, prepareErr := store.BeginTxx(ctx.Context(), nil)
				if prepareErr != nil {
					return fiber.NewError(fiber.StatusServiceUnavailable, "fallback operation storage unavailable")
				}
				// A gateway dependency timeout can close the replay connection while
				// the legacy handler is still waiting on another fallback transaction.
				// Bound PostgreSQL lock/statement waits so that this transaction rolls
				// back instead of remaining idle in transaction and blocking retries.
				if _, prepareErr = prepareTx.ExecContext(ctx.Context(), `SET LOCAL statement_timeout = '10s'`); prepareErr != nil {
					_ = prepareTx.Rollback()
					return fiber.NewError(fiber.StatusServiceUnavailable, "fallback operation transaction unavailable")
				}
				txState = &persistence.TransactionState{Tx: prepareTx}
				ctx.Locals("migration.fallback.tx_state", txState)
				ctx.SetUserContext(persistence.WithTransaction(ctx.UserContext(), txState))
				persistence.BindTransactionCarrier(ctx.Context(), txState)
				defer func() {
					if txState != nil && txState.Tx != nil && !txState.Committed {
						_ = txState.Tx.Rollback()
					}
				}()
				if principalID := strings.TrimSpace(ctx.Get("X-Recovery-Principal-ID")); principalID != "" {
					ids, identityErr := store.NumericIDs()
					if identityErr == nil {
						principalID, identityErr = ids.ExternalPrincipal(ctx.Context(), principalID)
					}
					if identityErr != nil {
						_ = prepareTx.Rollback()
						return fiber.NewError(fiber.StatusServiceUnavailable, "fallback principal identity unavailable")
					}
					ctx.Locals(fallbackRecoveryPrincipalLocalKey, principalID)
				}
				// Allocate the canonical service UUID before the legacy handler
				// runs. The legacy row still uses its reserved numeric identity,
				// while the recovery command and the HTTP response expose this same
				// UUID to every subsequent CUD request.
				if strings.HasSuffix(strings.ToLower(ctx.Path()), "/gigs/drafts") && ctx.Method() == http.MethodPost {
					gigID, idErr := uuid.NewV7()
					if idErr != nil {
						return fiber.NewError(fiber.StatusServiceUnavailable, "fallback gig identity unavailable")
					}
					ctx.Locals("migration.fallback.aggregate_id", gigID.String())
				}
				if aggregateType == "order" && strings.HasSuffix(strings.ToLower(ctx.Path()), "/orders/start") && ctx.Method() == http.MethodPost {
					orderID, idErr := uuid.NewV7()
					if idErr != nil {
						return fiber.NewError(fiber.StatusServiceUnavailable, "fallback order identity unavailable")
					}
					ctx.Locals("migration.fallback.aggregate_id", orderID.String())
				}
				if fallbackCreatesIdentity(ctx.Path(), ctx.Method()) {
					if _, exists := ctx.Locals("migration.fallback.aggregate_id").(string); !exists || strings.TrimSpace(ctx.Locals("migration.fallback.aggregate_id").(string)) == "" {
						identityID, idErr := uuid.NewV7()
						if idErr != nil {
							return fiber.NewError(fiber.StatusServiceUnavailable, "fallback identity unavailable")
						}
						ctx.Locals("migration.fallback.aggregate_id", identityID.String())
					}
				}
				// Existing aggregate mutations carry their canonical UUID in the
				// route. Preserve it in the envelope metadata as well as the
				// command payload so recovery routing and Kafka partitioning can
				// correlate the command without decoding the payload first.
				if aggregateType == "gig" {
					aggregateID, _ := ctx.Locals("migration.fallback.aggregate_id").(string)
					if strings.TrimSpace(aggregateID) == "" {
						if gigID := strings.TrimSpace(ctx.Params("gig_id")); gigID != "" {
							ctx.Locals("migration.fallback.aggregate_id", gigID)
						}
					}
				}
				if strings.Contains(strings.ToLower(ctx.Path()), "/chat/") && ctx.Method() != http.MethodGet {
					var request struct {
						OrderID string `json:"order_id"`
						UserID  string `json:"user_id"`
					}
					if err := json.Unmarshal(ctx.Body(), &request); err != nil || request.OrderID == "" {
						// Public chat routes carry the order UUID in the URL; the
						// gateway adds it to its internal application request after
						// parsing the body, so it is not present in the original JSON.
						request.OrderID = recoveryOrderID(ctx)
					}
					if request.OrderID == "" {
						return fiber.NewError(fiber.StatusBadRequest, "invalid fallback chat request")
					}
					if request.UserID == "" {
						request.UserID = strings.TrimSpace(ctx.Get("X-Recovery-Principal-ID"))
					}
					if err := store.EnsureFallbackChatTx(ctx.Context(), prepareTx, request.OrderID, request.UserID); err != nil {
						return fiber.NewError(fiber.StatusServiceUnavailable, "fallback chat context unavailable")
					}
				}
				if aggregateType == "chat" {
					_, sellerID, participantErr := store.FallbackChatParticipants(ctx.Context(), recoveryOrderID(ctx))
					if participantErr != nil {
						log.Printf("fallback chat participant mapping failed command_id=%s: %v", commandID, participantErr)
						return fiber.NewError(fiber.StatusServiceUnavailable, "fallback chat participant mapping unavailable")
					}
					ctx.Locals("migration.fallback.seller_id", sellerID)
				}
				payload, payloadErr := FallbackPayload(ctx)
				var nestedIdentities []fallbackNestedIdentity
				if payloadErr == nil {
					payload, nestedIdentities, payloadErr = enrichFallbackNestedIDs(ctx.Path(), payload)
					if payloadErr == nil && len(nestedIdentities) > 0 {
						// The legacy handler and the recovery envelope must consume the
						// same nested identities. Set the enriched body before routing.
						ctx.Request().SetBody(payload)
					}
				}
				if payloadErr != nil {
					log.Printf("fallback payload mapping failed command_id=%s path=%s aggregate=%s: %v", commandID, ctx.Path(), aggregateType, payloadErr)
					return fiber.NewError(fiber.StatusServiceUnavailable, "fallback operation payload unavailable")
				}
				metadata, _ := events.FallbackMetadataFromContext(ctx.Context())
				if metadata.ReservedUUIDs == nil {
					metadata.ReservedUUIDs = make(map[string]string)
				}
				if aggregateID, ok := ctx.Locals("migration.fallback.aggregate_id").(string); ok && aggregateID != "" {
					metadata.ReservedUUIDs[aggregateType] = aggregateID
					if primary := fallbackPrimaryIdentity(ctx.Path(), ctx.Method()); primary != "" {
						metadata.ReservedUUIDs[primary] = aggregateID
					}
				}
				if prepareErr == nil {
					prepareErr = persistFallbackNestedIDs(ctx.Context(), prepareTx, nestedIdentities)
				}
				if prepareErr == nil {
					if aggregateType == "order" && strings.HasSuffix(strings.ToLower(ctx.Path()), "/orders/start") {
						aggregateID, _ := ctx.Locals("migration.fallback.aggregate_id").(string)
						buyerID := strings.TrimSpace(ctx.Get("X-Recovery-Principal-ID"))
						payload, prepareErr = store.NormalizeFallbackOrderPayload(ctx.Context(), prepareTx, payload, aggregateID, buyerID)
					}
				}
				if prepareErr == nil && fallbackCreatesIdentity(ctx.Path(), ctx.Method()) {
					for _, entityType := range fallbackIdentityTypes(ctx.Path(), ctx.Method()) {
						reserved, reserveErr := store.ReserveFallbackIdentityTx(ctx.Context(), prepareTx)
						if reserveErr != nil {
							prepareErr = reserveErr
							break
						}
						externalID := strings.TrimSpace(metadata.ReservedUUIDs[entityType])
						if externalID == "" {
							allocated, uuidErr := uuid.NewV7()
							if uuidErr != nil {
								prepareErr = uuidErr
								break
							}
							externalID = allocated.String()
							metadata.ReservedUUIDs[entityType] = externalID
						}
						metadata.ReservedIDs = append(metadata.ReservedIDs, reserved)
						if _, prepareErr = prepareTx.ExecContext(ctx.Context(), `INSERT INTO migration_id_mapping (entity_type,uuid_id,legacy_id) OVERRIDING SYSTEM VALUE VALUES ($1,$2::uuid,$3) ON CONFLICT (entity_type,uuid_id) DO NOTHING`, entityType, externalID, reserved); prepareErr != nil {
							break
						}
					}
				}
				if prepareErr != nil {
					_ = prepareTx.Rollback()
					txState = nil
				}
				if prepareErr == nil {
					payload, prepareErr = enrichFallbackIdentityPayload(payload, metadata)
				}
				if prepareErr == nil && strings.HasSuffix(strings.ToLower(ctx.Path()), "/auth/sign-up") {
					// Auth owns the credential by user UUID; the signup session and
					// client are additional identities carried in the same command.
					if userID := strings.TrimSpace(metadata.ReservedUUIDs["user"]); userID != "" {
						ctx.Locals("migration.fallback.aggregate_id", userID)
					}
				}
				if prepareErr == nil {
					envelope := fallbackEnvelope(ctx, commandID, correlationID, idempotencyKey, aggregateType, payload)
					var uuidID *string
					if aggregateID, ok := ctx.Locals("migration.fallback.aggregate_id").(string); ok && aggregateID != "" {
						uuidID = &aggregateID
					}
					prepareErr = persistence.NewMigrationRepository(prepareTx).EnqueueFallback(ctx.Context(), persistence.FallbackOperation{
						CommandID: commandID, CorrelationID: correlationID, IdempotencyKey: idempotencyKey,
						AggregateType: aggregateType, Operation: fallbackOperation(ctx), Payload: payload,
						LegacyID: firstLegacyID(metadata), UUIDID: uuidID,
					}, envelope, topic, aggregateType+":"+commandID)
					if prepareErr != nil {
						_ = prepareTx.Rollback()
						txState = nil
					}
					// Order start is owned by two consumers: order-service persists
					// the order, while order-saga-service creates the saga session.
					// They intentionally use separate recovery topics and command IDs,
					// but share the same canonical order UUID and idempotency key.
					if prepareErr == nil && aggregateType == "order" && strings.HasSuffix(strings.ToLower(ctx.Path()), "/orders/start") {
						sagaCommandID, sagaIDErr := uuid.NewV7()
						if sagaIDErr != nil {
							prepareErr = sagaIDErr
						}
						if prepareErr != nil {
							_ = prepareTx.Rollback()
							txState = nil
						}
						if prepareErr == nil {
							sagaEnvelope := envelope
							sagaEventID, eventIDErr := uuid.NewV7()
							if eventIDErr != nil {
								prepareErr = eventIDErr
							} else {
								sagaEnvelope.EventID = sagaEventID.String()
								sagaEnvelope.CommandID = sagaCommandID.String()
								sagaEnvelope.EventType = "recovery.order_saga.post"
								sagaEnvelope.AggregateType = "order_saga"
								sagaEnvelope.AggregateID, _ = ctx.Locals("migration.fallback.aggregate_id").(string)
								sagaPayload := append([]byte(nil), payload...)
								sagaEnvelope.Payload = sagaPayload
								prepareErr = persistence.NewMigrationRepository(prepareTx).EnqueueFallback(ctx.Context(), persistence.FallbackOperation{
									CommandID: sagaCommandID.String(), CorrelationID: correlationID, IdempotencyKey: idempotencyKey + ":order-saga",
									AggregateType: "order_saga", Operation: fallbackOperation(ctx), Payload: sagaPayload,
								}, sagaEnvelope, "migration.recovery.commands.order_saga", "order_saga:"+sagaCommandID.String())
								if prepareErr != nil {
									_ = prepareTx.Rollback()
									txState = nil
								}
							}
						}
					}
				}
				if prepareErr != nil {
					log.Printf("fallback capture prepare failed command_id=%s path=%s aggregate=%s: %v", commandID, ctx.Path(), aggregateType, prepareErr)
					return fiber.NewError(fiber.StatusServiceUnavailable, "fallback operation storage unavailable")
				}
			}
		}
		err := ctx.Next()
		if err != nil || store == nil || !isFallbackWrite(ctx) || ctx.Response().StatusCode() < 200 || ctx.Response().StatusCode() >= 300 {
			if txState != nil && !txState.Committed {
				_ = txState.Tx.Rollback()
			}
			if commandID != "" && store != nil && (err != nil || ctx.Response().StatusCode() < 200 || ctx.Response().StatusCode() >= 300) {
				_ = store.MarkFallbackCaptureFailure(ctx.Context(), commandID, err)
			}
			return err
		}
		if commandID == "" {
			return nil
		}
		if txState != nil && !txState.Committed {
			if err := store.CommitFallbackTransaction(ctx.UserContext(), txState.Tx); err != nil {
				return fmt.Errorf("commit fallback write transaction: %w", err)
			}
			txState.Committed = true
		}
		// The recovery intent and Kafka envelope were inserted before the
		// handler in the same transaction. The handler commit therefore makes
		// the business write and outbox visible atomically.
		return nil
	}
}

func fallbackEnvelope(ctx *fiber.Ctx, commandID, correlationID, idempotencyKey, aggregateType string, payload []byte) events.Envelope {
	aggregateID, _ := ctx.Locals("migration.fallback.aggregate_id").(string)
	recoveryPrincipalID, _ := ctx.Locals(fallbackRecoveryPrincipalLocalKey).(string)
	if strings.TrimSpace(recoveryPrincipalID) == "" {
		recoveryPrincipalID = strings.TrimSpace(ctx.Get("X-Recovery-Principal-ID"))
	}
	eventID, err := uuid.NewV7()
	if err != nil {
		eventID = uuid.Nil
	}
	return events.Envelope{
		EventID: eventID.String(), CommandID: commandID, CorrelationID: correlationID,
		CausationID: ctx.Get("X-Request-ID"), EventType: "recovery." + aggregateType + "." + fallbackOperation(ctx),
		Operation: fallbackOperation(ctx), CommandMethod: ctx.Method(), CommandPath: ctx.OriginalURL(),
		IdempotencyKey: idempotencyKey, RecoveryPrincipalID: recoveryPrincipalID,
		RecoveryAccessToken: strings.TrimPrefix(strings.TrimSpace(ctx.Get("Authorization")), "Bearer "),
		TestRunID:           strings.TrimSpace(ctx.Get("X-Test-Run-ID")),
		RecoveryUsername:    strings.TrimSpace(ctx.Get("X-Recovery-Username")), RecoveryEmail: strings.TrimSpace(ctx.Get("X-Recovery-Email")),
		SchemaVersion: 1, AggregateType: aggregateType, AggregateID: aggregateID, SourceService: "monolith-fallback", OccurredAt: time.Now().UTC(), Payload: payload,
	}
}

func fallbackOperation(ctx *fiber.Ctx) string {
	operation := strings.ToLower(ctx.Method())
	path := strings.ToLower(ctx.Path())
	if strings.Contains(path, "/chat/messages") && ctx.Method() == http.MethodPost {
		return "message"
	}
	return operation
}

func firstLegacyID(metadata *events.FallbackMetadata) *int64 {
	if metadata == nil {
		return nil
	}
	ids := metadata.LegacyIDs
	if len(ids) == 0 {
		ids = metadata.ReservedIDs
	}
	if len(ids) == 0 {
		return nil
	}
	id := ids[0]
	return &id
}

func isFallbackWrite(ctx *fiber.Ctx) bool {
	if strings.TrimSpace(ctx.Get("X-Command-ID")) == "" {
		return false
	}
	switch ctx.Method() {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return strings.HasPrefix(ctx.Path(), "/api/v2/") || strings.HasPrefix(ctx.Path(), "/v2/")
	default:
		return false
	}
}

func aggregateTypeFromPath(path string) string {
	path = strings.ToLower(path)
	// Reviews are nested below orders, but their recovery identity belongs to
	// the review aggregate, not the parent order aggregate.
	if strings.HasSuffix(path, "/reviews") {
		return "review"
	}
	// Nested resources must be classified by their most specific owner. The
	// ordered table avoids Go map iteration deciding whether
	// /users/.../orders/.../chat is an order or chat command.
	prefixes := []struct {
		prefix    string
		aggregate string
	}{
		{prefix: "/chat/", aggregate: "chat"},
		{prefix: "/files/", aggregate: "file"},
		{prefix: "/auth/", aggregate: "auth"},
		{prefix: "/gigs/", aggregate: "gig"},
		{prefix: "/orders/", aggregate: "order"},
		{prefix: "/reviews/", aggregate: "review"},
		{prefix: "/onboarding/", aggregate: "payment"},
		{prefix: "/payments/", aggregate: "payment"},
		{prefix: "/registration/", aggregate: "registration"},
		{prefix: "/users/", aggregate: "user"},
	}
	for _, item := range prefixes {
		if strings.Contains(path, item.prefix) {
			return item.aggregate
		}
	}
	return ""
}

func fallbackCreatesIdentity(path, method string) bool {
	return len(fallbackIdentityTypes(path, method)) > 0
}

// fallbackIdentityTypes returns every legacy identity allocated by one
// fallback handler. Keeping this list at the capture boundary prevents the
// handler's individual CreateIdentity calls from inventing unrelated UUIDs.
func fallbackIdentityTypes(path, method string) []string {
	if method != http.MethodPost {
		return nil
	}
	path = strings.ToLower(path)
	switch {
	case strings.HasSuffix(path, "/auth/sign-up"):
		return []string{"signup_session", "client", "user"}
	case strings.HasSuffix(path, "/auth/refresh"):
		return []string{"refresh_token"}
	case strings.HasSuffix(path, "/gigs/drafts"):
		return []string{"gig"}
	case strings.HasSuffix(path, "/orders/start"):
		return []string{"order", "saga"}
	case strings.Contains(path, "/orders/") && strings.HasSuffix(path, "/dispute/resolve"):
		return []string{"payment_release"}
	case strings.HasSuffix(path, "/reviews"):
		return []string{"review"}
	case strings.Contains(path, "/chat/attachments/"):
		return []string{"file"}
	case strings.Contains(path, "/chat/messages"):
		return []string{"chat_message"}
	case strings.Contains(path, "/files/"):
		return []string{"file"}
	case strings.Contains(path, "/onboarding"):
		return []string{"payment_intent"}
	default:
		return nil
	}
}

func fallbackPrimaryIdentity(path, method string) string {
	types := fallbackIdentityTypes(path, method)
	if len(types) == 0 {
		return ""
	}
	if strings.HasSuffix(strings.ToLower(path), "/auth/sign-up") {
		return "user"
	}
	return types[0]
}

func enrichFallbackIdentityPayload(payload []byte, metadata *events.FallbackMetadata) ([]byte, error) {
	if metadata == nil || len(metadata.ReservedUUIDs) == 0 {
		return payload, nil
	}
	var fields map[string]any
	if err := json.Unmarshal(payload, &fields); err != nil {
		return nil, fmt.Errorf("decode identity fallback payload: %w", err)
	}
	for entity, field := range map[string]string{
		"gig": "gig_id", "user": "user_id", "client": "client_id", "signup_session": "session_id",
		"order": "order_id", "saga": "saga_id", "review": "review_id",
		"chat_message": "message_id", "file": "file_id", "payment_intent": "payment_intent_id",
		"payment_release": "payment_release_id",
	} {
		if id := strings.TrimSpace(metadata.ReservedUUIDs[entity]); id != "" {
			// The fallback boundary owns the external identity. Never preserve a
			// numeric legacy value supplied by a handler/client when a UUID was
			// reserved for this transaction; otherwise recovery can target a
			// different aggregate than the committed mapping.
			fields[field] = id
		}
	}
	encoded, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("encode identity fallback payload: %w", err)
	}
	return encoded, nil
}
