package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"ofm_backend/internal/persistence"
)

var entityTypeByField = map[string]string{
	"user_id":            "user",
	"buyer_id":           "user",
	"seller_id":          "user",
	"seller_user_id":     "user",
	"buyer_user_id":      "user",
	"owner_id":           "user",
	"sender_user_id":     "user",
	"initiator_user_id":  "user",
	"freelancer_id":      "user",
	"gig_id":             "gig",
	"avatar_id":          "file",
	"order_id":           "order",
	"package_id":         "package",
	"question_id":        "question",
	"file_id":            "file",
	"picture_file_id":    "file",
	"payment_intent_id":  "payment_intent",
	"payment_release_id": "payment_release",
	"review_id":          "review",
	"session_id":         "registration",
	"registration_id":    "registration",
	"saga_id":            "saga",
}

// eventIdentityID returns the UUID owned by the event's aggregate family.
// Some child-table CDC envelopes retain the parent gig UUID in aggregate_id;
// their payload carries the child UUID that must be registered in id_mapping.
func eventIdentityID(event events.Envelope) string {
	identity := event.AggregateID
	field := map[string]string{
		"package": "package_id", "packages": "package_id", "gig_packages": "package_id",
		"question": "question_id", "questions": "question_id", "gig_questions": "question_id",
		"media": "media_id", "gig_media": "media_id",
		"file": "file_id", "files": "file_id",
	}[event.AggregateType]
	if field == "" || len(event.Payload) == 0 {
		return identity
	}
	var payload map[string]any
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return identity
	}
	if value, ok := payload[field].(string); ok && uuid.Validate(value) == nil {
		return value
	}
	return identity
}

// normalizeProjectionIDs translates UUID entity references in one Kafka
// payload to the numeric IDs used by the legacy schema. The operation runs in
// the projection transaction, so mapping creation and entity persistence are
// atomic.
func normalizeProjectionIDs(ctx context.Context, tx *sqlx.Tx, event events.Envelope) (events.Envelope, error) {
	resolver, err := persistence.NewProjectionIdentityResolver(tx)
	if err != nil {
		return event, err
	}
	identities := make(map[projectionIdentity]struct{})
	if _, err := uuid.Parse(event.AggregateID); err == nil {
		identities[projectionIdentity{entityType: entityType(event.AggregateType, ""), uuidID: event.AggregateID}] = struct{}{}
	}
	var value any
	if err := json.Unmarshal(event.Payload, &value); err != nil {
		return event, fmt.Errorf("decode projection payload for numeric IDs: %w", err)
	}
	collectProjectionIdentities(value, "", identities)
	ordered := make([]projectionIdentity, 0, len(identities))
	for identity := range identities {
		ordered = append(ordered, identity)
	}
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].entityType != ordered[j].entityType {
			return ordered[i].entityType < ordered[j].entityType
		}
		return ordered[i].uuidID < ordered[j].uuidID
	})
	resolved := make(map[projectionIdentity]int64, len(ordered))
	for _, identity := range ordered {
		id, resolveErr := resolver.ResolveExternalID(ctx, identity.entityType, identity.uuidID)
		if resolveErr != nil {
			return event, fmt.Errorf("resolve %s projection identity %s: %w", identity.entityType, identity.uuidID, resolveErr)
		}
		resolved[identity] = id
	}
	if _, err := uuid.Parse(event.AggregateID); err == nil {
		id := resolved[projectionIdentity{entityType: entityType(event.AggregateType, ""), uuidID: event.AggregateID}]
		event.AggregateID = fmt.Sprintf("%d", id)
	}
	if err := normalizeJSON(value, "", resolved); err != nil {
		return event, err
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return event, fmt.Errorf("encode numeric projection payload: %w", err)
	}
	event.Payload = payload
	return event, nil
}

type projectionIdentity struct {
	entityType string
	uuidID     string
}

func collectProjectionIdentities(value any, field string, identities map[projectionIdentity]struct{}) {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if text, ok := child.(string); ok && isEntityID(key) {
				if _, err := uuid.Parse(text); err == nil {
					identities[projectionIdentity{entityType: entityType("", key), uuidID: text}] = struct{}{}
				}
			}
			collectProjectionIdentities(child, key, identities)
		}
	case []any:
		for _, child := range node {
			collectProjectionIdentities(child, field, identities)
		}
	}
}

func normalizeJSON(value any, field string, resolved map[projectionIdentity]int64) error {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if err := normalizeJSON(child, key, resolved); err != nil {
				return err
			}
			if text, ok := node[key].(string); ok && isEntityID(key) {
				if _, err := uuid.Parse(text); err == nil {
					identity := projectionIdentity{entityType: entityType("", key), uuidID: text}
					id, ok := resolved[identity]
					if !ok {
						return fmt.Errorf("projection identity %s %s was not resolved", identity.entityType, identity.uuidID)
					}
					node[key] = fmt.Sprintf("%d", id)
				}
			}
		}
	case []any:
		for _, child := range node {
			if err := normalizeJSON(child, field, resolved); err != nil {
				return err
			}
		}
	}
	return nil
}

func isEntityID(field string) bool {
	return strings.HasSuffix(field, "_id") && field != "event_id" && field != "stripe_account_id" && field != "stripe_transfer_id" && field != "stripe_refund_id"
}

func entityType(aggregateType, field string) string {
	if aggregateType != "" {
		parts := strings.Split(aggregateType, ".")
		name := strings.TrimSuffix(parts[len(parts)-1], "s")
		if canonical, ok := map[string]string{
			"user": "user", "users": "user", "gig": "gig", "gigs": "gig",
			"order": "order", "orders": "order", "package": "package", "packages": "package",
			"gig_package": "package", "gig_question": "question", "gig_media": "media",
			"review": "review", "reviews": "review", "file": "file", "files": "file",
			"payment_intent": "payment_intent", "payment_intents": "payment_intent",
			"payment_release": "payment_release", "payment_releases": "payment_release",
			"payment_webhook_event": "payment_webhook_event", "payment_webhook_events": "payment_webhook_event",
			"connect_account": "connect_account", "connect_accounts": "connect_account",
		}[name]; ok {
			return canonical
		}
		return name
	}
	if mapped, ok := entityTypeByField[field]; ok {
		return mapped
	}
	name := strings.TrimSuffix(field, "_id")
	return name
}
