package service

import (
	"context"

	"github.com/jmoiron/sqlx"
	"ofm_backend/internal/persistence"
)

// PaymentService owns Stripe checkout, onboarding, and webhook persistence for the monolith.
type PaymentService interface {
	CreateCheckoutSession(ctx context.Context, cmd CreateCheckoutSessionCommand) (*CreateCheckoutSessionResult, error)
	StartFreelancerOnboarding(ctx context.Context, cmd StartFreelancerOnboardingCommand) (*StartFreelancerOnboardingResult, error)
	HandlePaymentWebhook(ctx context.Context, payload []byte, signature string) error
	SettleFakePayment(ctx context.Context, cmd SettleFakePaymentCommand) error
	HandleConnectWebhook(ctx context.Context, payload []byte, signature string) error
	GetConnectStatus(ctx context.Context, userID string) (*GetConnectStatusResult, error)
}

// SettleFakePayment applies the local fake Stripe success response to a legacy
// payment intent and its order in one database transaction.
type SettleFakePaymentCommand struct {
	EventID         string
	OrderID         string
	PaymentIntentID string
}

// CreateCheckoutSessionCommand starts a Stripe Checkout session for one order.
type CreateCheckoutSessionCommand struct {
	OrderID string
	BuyerID string
}

// CreateCheckoutSessionResult reports the persisted checkout session state.
type CreateCheckoutSessionResult struct {
	OrderID         string `json:"order_id"`
	PaymentIntentID string `json:"payment_intent_id"`
	StripePaymentID string `json:"stripe_payment_intent_id"`
	CheckoutURL     string `json:"checkout_url"`
	Status          string `json:"status"`
	OccurredAt      string `json:"occurred_at"`
}

// StartFreelancerOnboardingCommand starts Stripe Connect onboarding for one user.
type StartFreelancerOnboardingCommand struct {
	UserID      string
	Country     string
	ReturnURL   string
	RefreshURL  string
	RequestedBy string
}

// StartFreelancerOnboardingResult reports the onboarding account and URL.
type StartFreelancerOnboardingResult struct {
	UserID           string `json:"user_id"`
	StripeAccountID  string `json:"stripe_account_id"`
	OnboardingURL    string `json:"onboarding_url"`
	Status           string `json:"status"`
	DetailsSubmitted bool   `json:"details_submitted"`
	ChargesEnabled   bool   `json:"charges_enabled"`
	PayoutsEnabled   bool   `json:"payouts_enabled"`
	DisabledReason   string `json:"disabled_reason,omitempty"`
	OccurredAt       string `json:"occurred_at"`
}

// GetConnectStatusResult reports the current Connect account state.
type GetConnectStatusResult struct {
	UserID          string `json:"user_id"`
	StripeAccountID string `json:"stripe_account_id"`
	Status          string `json:"status"`
	DisabledReason  string `json:"disabled_reason,omitempty"`
	OccurredAt      string `json:"occurred_at"`
}

// paymentService uses the shared monolith database for payment persistence.
type paymentService struct {
	db  *sqlx.DB
	ids *persistence.NumericIDResolver
}
