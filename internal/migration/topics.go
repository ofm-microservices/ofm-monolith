package migration

import (
	"fmt"
	"strings"
)

// RequiredTopics is the canonical event-family inventory consumed by the
// monolith projection. Operators may add topics, but must not omit these.
var RequiredTopics = []string{
	"migration.registration.started", "migration.registration.code.sent", "migration.registration.email.verified", "migration.registration.completed", "migration.registration.failed",
	"migration.registration-saga-service.registration.changed",
	"migration.auth.credentials.created", "migration.auth.credentials.updated", "migration.auth.credentials.verified", "migration.auth.credentials.deactivated", "migration.auth.role.assigned", "migration.auth.email_verification_codes.changed", "migration.auth.auth_user_roles.changed", "migration.auth.refresh_tokens.changed",
	"migration.user.profile.created", "migration.user.profile.updated", "migration.user.profile.activated", "migration.user.profile.deactivated",
	"migration.gig-service.gigs.changed", "migration.gig-service.gig_packages.changed", "migration.gig-service.gig_questions.changed", "migration.gig-service.gig_media.changed",
	"migration.order-service.orders.changed", "migration.order-saga-service.order_saga.changed", "migration.chat-service.chat.changed", "migration.file-service.files.changed",
	"migration.payment-service.payment_intents.changed", "migration.payment-service.connect_accounts.changed", "migration.payment-service.payment_webhook_events.changed", "migration.payment-service.payment_releases.changed",
	"migration.review-service.reviews.changed",
	"migration.recovery.completed",
	"migration.recovery.commands",
}

// DefaultTopics returns the complete comma-separated topic configuration for
// a monolith deployment.
func DefaultTopics() string { return strings.Join(RequiredTopics, ",") }

// ValidateTopics verifies that every canonical event family is subscribed.
func ValidateTopics(configured string) error {
	set := make(map[string]struct{})
	for _, topic := range strings.Split(configured, ",") {
		if topic = strings.TrimSpace(topic); topic != "" {
			set[topic] = struct{}{}
		}
	}
	for _, topic := range RequiredTopics {
		if _, ok := set[topic]; !ok {
			return fmt.Errorf("required migration topic missing: %s", topic)
		}
	}
	return nil
}
