package service

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"ofm_backend/internal/persistence"
)

func (s *paymentService) SettleFakePayment(ctx context.Context, cmd SettleFakePaymentCommand) error {
	if !fakeStripeEnabled() {
		return fmt.Errorf("fake Stripe settlement is disabled")
	}
	cmd.EventID = strings.TrimSpace(cmd.EventID)
	cmd.OrderID = strings.TrimSpace(cmd.OrderID)
	cmd.PaymentIntentID = strings.TrimSpace(cmd.PaymentIntentID)
	if cmd.EventID == "" || cmd.OrderID == "" || cmd.PaymentIntentID == "" {
		return fmt.Errorf("fake Stripe event, order, and payment intent IDs are required")
	}
	if s.ids == nil {
		return fmt.Errorf("numeric identity store unavailable")
	}
	orderID, err := s.ids.Resolve(ctx, "order", cmd.OrderID)
	if err != nil {
		return err
	}
	paymentIntentID, err := s.ids.Resolve(ctx, "payment_intent", cmd.PaymentIntentID)
	if err != nil {
		return err
	}
	payload, err := json.Marshal(map[string]string{
		"id": cmd.EventID, "type": "payment_intent.succeeded", "payment_intent_id": cmd.PaymentIntentID,
		"order_id": cmd.OrderID, "status": paymentStatusPaid,
	})
	if err != nil {
		return err
	}
	var tx *sqlx.Tx
	if state, ok := persistence.TransactionFromContext(ctx); ok {
		tx = state.Tx
	} else {
		tx, err = s.db.BeginTxx(ctx, nil)
	}
	if err != nil {
		return fmt.Errorf("begin fake Stripe settlement: %w", err)
	}
	defer tx.Rollback()
	var existingID int64
	if err := tx.GetContext(ctx, &existingID, `SELECT payment_intent_id FROM payment_intents WHERE payment_intent_id=$1 AND order_id=$2 FOR UPDATE`, paymentIntentID, orderID); err != nil {
		return fmt.Errorf("fake Stripe payment intent does not belong to order: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO payment_webhook_events (event_id,provider,order_id,payment_intent_id,status,payload_json,created_at) VALUES ($1,'fake-stripe',$2,$3,$4,$5,now()) ON CONFLICT (event_id) DO NOTHING`, cmd.EventID, orderID, paymentIntentID, paymentStatusPaid, string(payload)); err != nil {
		return fmt.Errorf("record fake Stripe webhook event: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE payment_intents SET status=$1,updated_at=now() WHERE payment_intent_id=$2 AND order_id=$3`, paymentStatusPaid, paymentIntentID, orderID); err != nil {
		return fmt.Errorf("mark fake Stripe payment intent paid: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE orders SET status='confirmed',updated_at=now() WHERE order_id=$1 AND status IN ('payment_pending','confirmed')`, orderID)
	if err != nil {
		return fmt.Errorf("confirm order after fake Stripe payment: %w", err)
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		return fmt.Errorf("order is not awaiting payment")
	}
	if err := persistence.CommitContext(ctx, tx); err != nil {
		return fmt.Errorf("commit fake Stripe settlement: %w", err)
	}
	return nil
}

func fakeStripeEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("STRIPE_FAKE_ENABLED")), "true")
}

func (s *paymentService) createFakeCheckoutSession(ctx context.Context, cmd CreateCheckoutSessionCommand) (*CreateCheckoutSessionResult, error) {
	order, err := s.getCheckoutOrder(ctx, cmd.OrderID)
	if err != nil {
		return nil, err
	}
	if cmd.BuyerID != "" && cmd.BuyerID != order.BuyerID {
		return nil, fmt.Errorf("buyer is not order owner")
	}
	if existing, err := s.getPaymentIntentByOrderID(ctx, cmd.OrderID); err == nil && existing != nil {
		return &CreateCheckoutSessionResult{OrderID: existing.OrderID, PaymentIntentID: existing.PaymentIntentID, StripePaymentID: existing.ProviderIntentID, CheckoutURL: existing.CheckoutURL, Status: existing.Status, OccurredAt: existing.UpdatedAt.UTC().Format(time.RFC3339Nano)}, nil
	}
	if s.ids == nil {
		return nil, fmt.Errorf("numeric identity store unavailable")
	}
	id, _, err := s.ids.CreateIdentity(ctx, "payment_intent")
	if err != nil {
		return nil, err
	}
	intentID := strconv.FormatInt(id, 10)
	providerID := "pi_fake_" + intentID
	now := time.Now().UTC()
	if err := s.upsertPaymentIntent(ctx, paymentIntentRow{PaymentIntentID: intentID, OrderID: order.OrderID, Provider: "fake-stripe", ProviderIntentID: providerID, CheckoutURL: "http://fake-stripe.local/checkout/" + intentID, AmountCents: order.AmountCents, Currency: order.Currency, Status: paymentStatusPending, CreatedAt: now, UpdatedAt: now}); err != nil {
		return nil, err
	}
	if err := s.updateOrderPaymentIntent(ctx, order.OrderID, intentID); err != nil {
		return nil, err
	}
	return &CreateCheckoutSessionResult{OrderID: order.OrderID, PaymentIntentID: intentID, StripePaymentID: providerID, CheckoutURL: "http://fake-stripe.local/checkout/" + intentID, Status: paymentStatusPending, OccurredAt: now.Format(time.RFC3339Nano)}, nil
}

func (s *paymentService) startFakeOnboarding(ctx context.Context, cmd StartFreelancerOnboardingCommand) (*StartFreelancerOnboardingResult, error) {
	if strings.TrimSpace(cmd.UserID) == "" {
		return nil, fmt.Errorf("user ID is required")
	}
	accountRow, err := s.getConnectAccountByUserID(ctx, cmd.UserID)
	if err != nil {
		accountRow = nil
	}
	if accountRow == nil || accountRow.StripeAccountID == "" {
		accountRow = &connectAccountRow{UserID: cmd.UserID, StripeAccountID: "acct_fake_" + cmd.UserID, Status: connectStatusPending}
	}
	now := time.Now().UTC()
	accountRow.OnboardingURL = "http://fake-stripe.local/connect/onboarding/" + accountRow.StripeAccountID
	accountRow.Status = connectStatusPending
	accountRow.UpdatedAt = now
	if err := s.upsertConnectAccount(ctx, *accountRow); err != nil {
		return nil, err
	}
	return &StartFreelancerOnboardingResult{UserID: accountRow.UserID, StripeAccountID: accountRow.StripeAccountID, OnboardingURL: accountRow.OnboardingURL, Status: accountRow.Status, DetailsSubmitted: accountRow.DetailsSubmitted, ChargesEnabled: accountRow.ChargesEnabled, DisabledReason: accountRow.DisabledReason, OccurredAt: now.Format(time.RFC3339Nano)}, nil
}
