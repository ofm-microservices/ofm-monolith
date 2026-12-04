package v2

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	requestmetadata "github.com/ofm-microservices/ofm-common/pkg/observability/metadata"
	"ofm_backend/cmd/ofm_backend/api/chat/model"
	"ofm_backend/cmd/ofm_backend/enum"
	"ofm_backend/internal/persistence"
)

type backendOrderEvent struct {
	Event                string `json:"event"`
	OrderID              string `json:"order_id"`
	Status               string `json:"status"`
	CurrentStep          string `json:"current_step"`
	ActorID              string `json:"actor_id,omitempty"`
	Message              string `json:"message,omitempty"`
	Reason               string `json:"reason,omitempty"`
	FreelancerPercentage int32  `json:"freelancer_percentage,omitempty"`
	CustomerPercentage   int32  `json:"customer_percentage,omitempty"`
	PaymentReleaseID     string `json:"payment_release_id,omitempty"`
	StripeTransferID     string `json:"stripe_transfer_id,omitempty"`
	StripeRefundID       string `json:"stripe_refund_id,omitempty"`
}

type realtimeOrderDelivery struct {
	EventID       string          `json:"event_id"`
	OperationID   string          `json:"operation_id"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   string          `json:"aggregate_id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	TestRunID     string          `json:"test_run_id,omitempty"`
	UserID        string          `json:"user_id"`
	DeliveryScope string          `json:"delivery_scope"`
	Type          string          `json:"type"`
	Payload       json.RawMessage `json:"payload"`
}

type realtimeRegistrationDelivery struct {
	EventID       string          `json:"event_id"`
	OperationID   string          `json:"operation_id"`
	AggregateType string          `json:"aggregate_type"`
	AggregateID   string          `json:"aggregate_id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	TestRunID     string          `json:"test_run_id,omitempty"`
	DeliveryScope string          `json:"delivery_scope"`
	Type          string          `json:"type"`
	Status        string          `json:"status"`
	Payload       json.RawMessage `json:"payload"`
}

// enqueueRealtimeRegistrationEvent writes a session-scoped registration
// notification in the same transaction as the legacy registration state
// change, allowing realtime-service to replay code and completion events.
func (h *Handler) enqueueRealtimeRegistrationEvent(ctx context.Context, tx *sqlx.Tx, sessionID, eventType, status string) error {
	if tx == nil {
		return fmt.Errorf("realtime registration outbox transaction is nil")
	}
	externalSessionID := sessionID
	if numericID, parseErr := strconv.ParseInt(strings.TrimSpace(sessionID), 10, 64); parseErr == nil && numericID > 0 {
		if metadata, ok := events.FallbackMetadataFromContext(ctx); ok {
			externalSessionID = strings.TrimSpace(metadata.ReservedUUIDs["signup_session"])
		}
		if externalSessionID == "" {
			if h.ids == nil {
				return fmt.Errorf("registration session identity resolver is unavailable")
			}
			var resolveErr error
			externalSessionID, resolveErr = h.ids.External(ctx, "signup_session", numericID)
			if resolveErr != nil {
				return fmt.Errorf("resolve registration session UUID: %w", resolveErr)
			}
		}
	}
	eventID := uuid.NewString()
	payload, err := json.Marshal(map[string]string{"session_id": externalSessionID, "status": status})
	if err != nil {
		return fmt.Errorf("encode registration notification payload: %w", err)
	}
	delivery, err := json.Marshal(realtimeRegistrationDelivery{
		EventID: eventID, OperationID: externalSessionID, AggregateType: "registration", AggregateID: externalSessionID,
		OccurredAt: time.Now().UTC(), TestRunID: requestmetadata.FromContext(ctx).TestRunID,
		DeliveryScope: "registration", Type: eventType, Status: status, Payload: payload,
	})
	if err != nil {
		return fmt.Errorf("encode registration realtime delivery: %w", err)
	}
	if err := persistence.NewRealtimeOutboxRepository(tx).EnqueueAggregate(ctx, eventID, "registration", externalSessionID, delivery); err != nil {
		return fmt.Errorf("enqueue registration realtime notification: %w", err)
	}
	return nil
}

// enqueueRealtimeOrderEvent stores one durable notification per recipient in
// the same PostgreSQL transaction as the monolith order transition.
func (h *Handler) enqueueRealtimeOrderEvent(ctx context.Context, tx *sqlx.Tx, recipientIDs []string, event backendOrderEvent, testRunID string) error {
	if tx == nil {
		return fmt.Errorf("realtime outbox transaction is nil")
	}
	notificationType := event.Event
	if notificationType == "order.accepted" {
		notificationType = "order.completed"
	}
	orderID := event.OrderID
	if h.ids != nil {
		if numericID, parseErr := strconv.ParseInt(orderID, 10, 64); parseErr == nil {
			resolved, err := h.ids.ExternalAny(ctx, numericID)
			if err != nil {
				return fmt.Errorf("resolve realtime order identity: %w", err)
			}
			orderID = resolved
		}
	}
	event.OrderID = orderID
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode order notification: %w", err)
	}
	seen := make(map[string]struct{}, len(recipientIDs))
	for _, userID := range recipientIDs {
		if userID == "" {
			continue
		}
		if _, exists := seen[userID]; exists {
			continue
		}
		seen[userID] = struct{}{}
		if numericID, parseErr := strconv.ParseInt(userID, 10, 64); parseErr == nil && h.ids != nil {
			resolved, err := h.ids.External(ctx, "user", numericID)
			if err != nil {
				return fmt.Errorf("resolve realtime recipient identity: %w", err)
			}
			userID = resolved
		}
		eventID := uuid.NewString()
		delivery, marshalErr := json.Marshal(realtimeOrderDelivery{
			EventID: eventID, OperationID: event.OrderID, AggregateType: "order",
			AggregateID: event.OrderID, OccurredAt: time.Now().UTC(), TestRunID: testRunID,
			UserID: userID, DeliveryScope: "user", Type: notificationType, Payload: payload,
		})
		if marshalErr != nil {
			return fmt.Errorf("encode realtime delivery: %w", marshalErr)
		}
		if err := persistence.NewRealtimeOutboxRepository(tx).Enqueue(ctx, eventID, event.OrderID, delivery); err != nil {
			return fmt.Errorf("enqueue realtime order notification for user %s: %w", userID, err)
		}
	}
	return nil
}

func (h *Handler) publishOrderEvent(recipientIDs []string, event backendOrderEvent) {
	if h == nil || h.ws == nil {
		return
	}

	payload, err := json.Marshal(event)
	if err != nil {
		return
	}

	request := model.WebSocketRequest{
		Type: enum.BackendEvent,
		Data: payload,
	}

	seen := make(map[string]struct{}, len(recipientIDs))
	for _, id := range recipientIDs {
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		_ = h.ws.SendJSON(id, request)
	}
}
