package service

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"ofm_backend/cmd/ofm_backend/utils"
	"ofm_backend/internal/mailer"
	"ofm_backend/internal/persistence"

	"github.com/jmoiron/sqlx"
	stripec "github.com/stripe/stripe-go/v85"
	account "github.com/stripe/stripe-go/v85/account"
	accountlink "github.com/stripe/stripe-go/v85/accountlink"
	checkoutsession "github.com/stripe/stripe-go/v85/checkout/session"
	"github.com/stripe/stripe-go/v85/webhook"
)

const (
	paymentStatusPending = "pending"
	paymentStatusPaid    = "paid"
	paymentStatusFailed  = "failed"

	connectStatusPending   = "pending"
	connectStatusCompleted = "completed"
	connectStatusDisabled  = "disabled"
)

var stripeKeyOnce sync.Once

type checkoutOrderRow struct {
	OrderID       string `db:"order_id"`
	BuyerID       string `db:"buyer_id"`
	BuyerEmail    string `db:"buyer_email"`
	SellerID      string `db:"seller_user_id"`
	GigID         string `db:"gig_id"`
	PackageID     string `db:"package_id"`
	PaymentID     string `db:"payment_id"`
	PaymentIntent string `db:"payment_intent_id"`
	AmountCents   int64  `db:"amount_cents"`
	Currency      string `db:"currency"`
	Status        string `db:"status"`
}

type paymentIntentRow struct {
	PaymentIntentID  string    `db:"payment_intent_id"`
	OrderID          string    `db:"order_id"`
	Provider         string    `db:"provider"`
	ProviderIntentID string    `db:"provider_intent_id"`
	CheckoutURL      string    `db:"checkout_url"`
	AmountCents      int64     `db:"amount_cents"`
	Currency         string    `db:"currency"`
	Status           string    `db:"status"`
	CreatedAt        time.Time `db:"created_at"`
	UpdatedAt        time.Time `db:"updated_at"`
}

type connectAccountRow struct {
	UserID           string    `db:"user_id"`
	StripeAccountID  string    `db:"stripe_account_id"`
	Status           string    `db:"status"`
	DetailsSubmitted bool      `db:"details_submitted"`
	ChargesEnabled   bool      `db:"charges_enabled"`
	PayoutsEnabled   bool      `db:"payouts_enabled"`
	DisabledReason   string    `db:"disabled_reason"`
	OnboardingURL    string    `db:"onboarding_url"`
	UpdatedAt        time.Time `db:"updated_at"`
}

type webhookEventRow struct {
	EventID         string    `db:"event_id"`
	Provider        string    `db:"provider"`
	OrderID         string    `db:"order_id"`
	PaymentIntentID string    `db:"payment_intent_id"`
	Status          string    `db:"status"`
	PayloadJSON     string    `db:"payload_json"`
	CreatedAt       time.Time `db:"created_at"`
}

// NewPaymentService constructs the Stripe-backed payment service.
func NewPaymentService(db *sqlx.DB) PaymentService {
	ids, _ := persistence.NewNumericIDResolver(db)
	return &paymentService{db: db, ids: ids}
}

type paymentContextExecutor interface {
	GetContext(context.Context, any, string, ...any) error
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func (s *paymentService) executor(ctx context.Context) paymentContextExecutor {
	if state, ok := persistence.TransactionFromContext(ctx); ok {
		return state.Tx
	}
	return s.db
}

func (s *paymentService) CreateCheckoutSession(ctx context.Context, cmd CreateCheckoutSessionCommand) (*CreateCheckoutSessionResult, error) {
	if fakeStripeEnabled() {
		return s.createFakeCheckoutSession(ctx, cmd)
	}
	if err := s.ensureStripeKey(); err != nil {
		return nil, err
	}
	order, err := s.getCheckoutOrder(ctx, cmd.OrderID)
	if err != nil {
		return nil, err
	}
	if cmd.BuyerID != "" && cmd.BuyerID != order.BuyerID {
		return nil, utils.ErrUnauthorized
	}
	if existing, err := s.getPaymentIntentByOrderID(ctx, cmd.OrderID); err == nil && existing != nil && strings.TrimSpace(existing.CheckoutURL) != "" {
		return &CreateCheckoutSessionResult{
			OrderID:         existing.OrderID,
			PaymentIntentID: existing.PaymentIntentID,
			StripePaymentID: existing.ProviderIntentID,
			CheckoutURL:     existing.CheckoutURL,
			Status:          existing.Status,
			OccurredAt:      existing.UpdatedAt.UTC().Format(time.RFC3339Nano),
		}, nil
	}

	if s.ids == nil {
		return nil, fmt.Errorf("numeric identity store unavailable")
	}
	intentNumericID, _, err := s.ids.CreateIdentity(ctx, "payment_intent")
	if err != nil {
		return nil, err
	}
	intentID := strconv.FormatInt(intentNumericID, 10)
	successURL := firstNonEmpty(
		os.Getenv("FRONTEND_HOST")+"/orders/checkout/success?session_id={CHECKOUT_SESSION_ID}",
		"http://localhost:3000/orders/checkout/success?session_id={CHECKOUT_SESSION_ID}",
	)
	cancelURL := firstNonEmpty(
		os.Getenv("FRONTEND_HOST")+"/orders/checkout/cancel?session_id={CHECKOUT_SESSION_ID}",
		"http://localhost:3000/orders/checkout/cancel?session_id={CHECKOUT_SESSION_ID}",
	)
	session, err := checkoutsession.New(&stripec.CheckoutSessionParams{
		Mode:              stripec.String(string(stripec.CheckoutSessionModePayment)),
		SuccessURL:        stripec.String(successURL),
		CancelURL:         stripec.String(cancelURL),
		ClientReferenceID: stripec.String(cmd.OrderID),
		CustomerEmail:     stripec.String(order.BuyerEmail),
		LineItems: []*stripec.CheckoutSessionLineItemParams{
			{
				Quantity: stripec.Int64(1),
				PriceData: &stripec.CheckoutSessionLineItemPriceDataParams{
					Currency:   stripec.String(strings.ToLower(strings.TrimSpace(order.Currency))),
					UnitAmount: stripec.Int64(order.AmountCents),
					ProductData: &stripec.CheckoutSessionLineItemPriceDataProductDataParams{
						Name:        stripec.String(order.OrderID),
						Description: stripec.String("OFM order checkout"),
						Metadata: map[string]string{
							"order_id":  order.OrderID,
							"buyer_id":  order.BuyerID,
							"seller_id": order.SellerID,
						},
					},
				},
			},
		},
		Metadata: map[string]string{
			"order_id":  order.OrderID,
			"buyer_id":  order.BuyerID,
			"seller_id": order.SellerID,
		},
		PaymentIntentData: &stripec.CheckoutSessionPaymentIntentDataParams{
			Metadata: map[string]string{
				"order_id":  order.OrderID,
				"buyer_id":  order.BuyerID,
				"seller_id": order.SellerID,
			},
		},
	})
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	if err := s.upsertPaymentIntent(ctx, paymentIntentRow{
		PaymentIntentID:  intentID,
		OrderID:          order.OrderID,
		Provider:         "stripe",
		ProviderIntentID: session.ID,
		CheckoutURL:      session.URL,
		AmountCents:      order.AmountCents,
		Currency:         order.Currency,
		Status:           paymentStatusPending,
		CreatedAt:        now,
		UpdatedAt:        now,
	}); err != nil {
		return nil, err
	}
	if err := s.updateOrderPaymentIntent(ctx, order.OrderID, intentID); err != nil {
		return nil, err
	}
	return &CreateCheckoutSessionResult{
		OrderID:         order.OrderID,
		PaymentIntentID: intentID,
		StripePaymentID: session.ID,
		CheckoutURL:     session.URL,
		Status:          paymentStatusPending,
		OccurredAt:      now.Format(time.RFC3339Nano),
	}, nil
}

func (s *paymentService) StartFreelancerOnboarding(ctx context.Context, cmd StartFreelancerOnboardingCommand) (*StartFreelancerOnboardingResult, error) {
	if fakeStripeEnabled() {
		return s.startFakeOnboarding(ctx, cmd)
	}
	if err := s.ensureStripeKey(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(cmd.UserID) == "" {
		return nil, utils.ErrInvalidParameter
	}
	email, err := s.getUserEmail(ctx, cmd.UserID)
	if err != nil {
		return nil, err
	}
	accountRow, err := s.getConnectAccountByUserID(ctx, cmd.UserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	now := time.Now().UTC()
	if accountRow == nil || strings.TrimSpace(accountRow.StripeAccountID) == "" {
		params := &stripec.AccountParams{
			Type:    stripec.String(string(stripec.AccountTypeExpress)),
			Country: stripec.String(firstNonEmpty(cmd.Country, os.Getenv("STRIPE_CONNECT_COUNTRY"), "US")),
			Email:   stripec.String(email),
			Metadata: map[string]string{
				"user_id": cmd.UserID,
			},
		}
		params.SetIdempotencyKey("freelancer-onboarding-account:" + strings.TrimSpace(cmd.UserID))
		stripeAccount, err := account.New(params)
		if err != nil {
			return nil, err
		}
		accountRow = &connectAccountRow{
			UserID:          cmd.UserID,
			StripeAccountID: stripeAccount.ID,
			Status:          connectStatusPending,
		}
	}
	onboarding, err := accountlink.New(&stripec.AccountLinkParams{
		Account:    stripec.String(accountRow.StripeAccountID),
		ReturnURL:  stripec.String(firstNonEmpty(cmd.ReturnURL, os.Getenv("STRIPE_CONNECT_RETURN_URL"), "http://localhost:3000/settings/payouts")),
		RefreshURL: stripec.String(firstNonEmpty(cmd.RefreshURL, os.Getenv("STRIPE_CONNECT_REFRESH_URL"), "http://localhost:3000/settings/payouts")),
		Type:       stripec.String(string(stripec.AccountLinkTypeAccountOnboarding)),
	})
	if err != nil {
		return nil, err
	}
	accountRow.OnboardingURL = onboarding.URL
	accountRow.Status = connectStatusPending
	accountRow.UpdatedAt = now
	if err := s.upsertConnectAccount(ctx, *accountRow); err != nil {
		return nil, err
	}
	return &StartFreelancerOnboardingResult{
		UserID:           accountRow.UserID,
		StripeAccountID:  accountRow.StripeAccountID,
		OnboardingURL:    onboarding.URL,
		Status:           accountRow.Status,
		DetailsSubmitted: accountRow.DetailsSubmitted,
		ChargesEnabled:   accountRow.ChargesEnabled,
		PayoutsEnabled:   accountRow.PayoutsEnabled,
		DisabledReason:   accountRow.DisabledReason,
		OccurredAt:       now.Format(time.RFC3339Nano),
	}, nil
}

func (s *paymentService) HandlePaymentWebhook(ctx context.Context, payload []byte, signature string) error {
	if err := s.ensureStripeKey(); err != nil {
		return err
	}
	event, err := webhook.ConstructEvent(payload, signature, os.Getenv("STRIPE_PAYMENT_WEBHOOK_SECRET"))
	if err != nil {
		return err
	}
	if exists, err := s.webhookEventExists(ctx, event.ID); err == nil && exists {
		return nil
	}
	occurredAt := time.Now().UTC()
	var orderID, paymentIntentID, status string
	switch event.Type {
	case "checkout.session.completed":
		var session stripec.CheckoutSession
		if err := json.Unmarshal(event.Data.Raw, &session); err != nil {
			return err
		}
		orderID = strings.TrimSpace(session.ClientReferenceID)
		if orderID == "" {
			orderID = strings.TrimSpace(session.Metadata["order_id"])
		}
		status = paymentStatusPaid
		paymentIntentID = session.ID
	case "payment_intent.succeeded":
		var intent stripec.PaymentIntent
		if err := json.Unmarshal(event.Data.Raw, &intent); err != nil {
			return err
		}
		orderID = strings.TrimSpace(intent.Metadata["order_id"])
		status = paymentStatusPaid
		paymentIntentID = intent.ID
	case "payment_intent.payment_failed", "payment_intent.canceled":
		var intent stripec.PaymentIntent
		if err := json.Unmarshal(event.Data.Raw, &intent); err != nil {
			return err
		}
		orderID = strings.TrimSpace(intent.Metadata["order_id"])
		status = paymentStatusFailed
		paymentIntentID = intent.ID
	default:
		status = strings.TrimSpace(string(event.Type))
	}
	if err := s.createWebhookEvent(ctx, webhookEventRow{
		EventID:         event.ID,
		Provider:        "stripe",
		OrderID:         orderID,
		PaymentIntentID: paymentIntentID,
		Status:          status,
		PayloadJSON:     string(payload),
		CreatedAt:       occurredAt,
	}); err != nil {
		return err
	}
	if paymentIntentID != "" {
		if err := s.updatePaymentIntentByOrderID(ctx, orderID, paymentIntentID, status); err != nil {
			return err
		}
	}
	if orderID != "" && status == paymentStatusPaid {
		if err := s.updateOrderStatus(ctx, orderID, "confirmed"); err != nil {
			return err
		}
		_ = s.sendReceiptEmail(ctx, orderID)
	}
	return nil
}

func (s *paymentService) HandleConnectWebhook(ctx context.Context, payload []byte, signature string) error {
	if err := s.ensureStripeKey(); err != nil {
		return err
	}
	event, err := webhook.ConstructEvent(payload, signature, os.Getenv("STRIPE_FREELANCER_ONBOARDING_WEBHOOK_SECRET"))
	if err != nil {
		return err
	}
	if exists, err := s.webhookEventExists(ctx, event.ID); err == nil && exists {
		return nil
	}
	occurredAt := time.Now().UTC()
	var stripeAccountID, userID, status, disabledReason string
	var detailsSubmitted, chargesEnabled, payoutsEnabled bool
	switch event.Type {
	case "account.updated", "account.application.deauthorized":
		var acct stripec.Account
		if err := json.Unmarshal(event.Data.Raw, &acct); err != nil {
			return err
		}
		stripeAccountID = acct.ID
		userID = acct.Metadata["user_id"]
		detailsSubmitted = acct.DetailsSubmitted
		chargesEnabled = acct.ChargesEnabled
		payoutsEnabled = acct.PayoutsEnabled
		disabledReason = string(acct.Requirements.DisabledReason)
		status = connectStatusPending
		if acct.ChargesEnabled && acct.PayoutsEnabled && acct.DetailsSubmitted {
			status = connectStatusCompleted
		}
		if disabledReason != "" {
			status = connectStatusDisabled
		}
	default:
		status = strings.TrimSpace(string(event.Type))
	}
	if err := s.createWebhookEvent(ctx, webhookEventRow{
		EventID:     event.ID,
		Provider:    "stripe_connect",
		Status:      status,
		PayloadJSON: string(payload),
		CreatedAt:   occurredAt,
	}); err != nil {
		return err
	}
	if stripeAccountID != "" {
		return s.upsertConnectAccount(ctx, connectAccountRow{
			UserID:           userID,
			StripeAccountID:  stripeAccountID,
			Status:           status,
			DetailsSubmitted: detailsSubmitted,
			ChargesEnabled:   chargesEnabled,
			PayoutsEnabled:   payoutsEnabled,
			DisabledReason:   disabledReason,
			UpdatedAt:        occurredAt,
		})
	}
	return nil
}

func (s *paymentService) GetConnectStatus(ctx context.Context, userID string) (*GetConnectStatusResult, error) {
	row, err := s.getConnectAccountByUserID(ctx, userID)
	if err != nil {
		return &GetConnectStatusResult{
			UserID:          userID,
			StripeAccountID: "",
			Status:          connectStatusPending,
			OccurredAt:      time.Now().UTC().Format(time.RFC3339Nano),
		}, nil
	}
	return &GetConnectStatusResult{
		UserID:          row.UserID,
		StripeAccountID: row.StripeAccountID,
		Status:          row.Status,
		DisabledReason:  row.DisabledReason,
		OccurredAt:      time.Now().UTC().Format(time.RFC3339Nano),
	}, nil
}

func (s *paymentService) ensureStripeKey() error {
	if strings.TrimSpace(os.Getenv("STRIPE_SECRET_KEY")) == "" {
		return errors.New("stripe secret key is not configured")
	}
	stripeKeyOnce.Do(func() {
		stripec.Key = os.Getenv("STRIPE_SECRET_KEY")
	})
	return nil
}

func (s *paymentService) getCheckoutOrder(ctx context.Context, orderID string) (*checkoutOrderRow, error) {
	var row checkoutOrderRow
	if err := s.executor(ctx).GetContext(ctx, &row, `
		SELECT
			o.order_id,
			o.buyer_id,
			COALESCE(b.email, '') AS buyer_email,
			o.seller_user_id,
			o.gig_id,
			o.package_id,
			COALESCE(o.payment_intent_id::text, '') AS payment_intent_id,
			p.price_cents AS amount_cents,
			g.currency,
			o.status
		FROM orders o
		JOIN packages p ON p.package_id = o.package_id
		JOIN services g ON g.gig_id = o.gig_id
		LEFT JOIN users b ON b.user_id = o.buyer_id
		WHERE o.order_id = $1::BIGINT
	`, orderID); err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *paymentService) getUserEmail(ctx context.Context, userID string) (string, error) {
	var email string
	if err := s.executor(ctx).GetContext(ctx, &email, `SELECT email FROM users WHERE user_id = $1::BIGINT`, userID); err != nil {
		return "", err
	}
	return email, nil
}

func (s *paymentService) getConnectAccountByUserID(ctx context.Context, userID string) (*connectAccountRow, error) {
	var row connectAccountRow
	if err := s.executor(ctx).GetContext(ctx, &row, `
		SELECT
			user_id,
			stripe_account_id,
			status,
			details_submitted,
			charges_enabled,
			payouts_enabled,
			COALESCE(disabled_reason, '') AS disabled_reason,
			COALESCE(onboarding_url, '') AS onboarding_url
		FROM connect_accounts
		WHERE user_id = $1::BIGINT
	`, userID); err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *paymentService) upsertConnectAccount(ctx context.Context, row connectAccountRow) error {
	_, err := s.executor(ctx).ExecContext(ctx, `
		INSERT INTO connect_accounts (
			user_id, stripe_account_id, status, details_submitted, charges_enabled, payouts_enabled, disabled_reason, onboarding_url, created_at, updated_at
		) VALUES ($1::BIGINT,$2,$3,$4,$5,$6,$7,$8,now(),$9)
		ON CONFLICT (user_id) DO UPDATE SET
			stripe_account_id = EXCLUDED.stripe_account_id,
			status = EXCLUDED.status,
			details_submitted = EXCLUDED.details_submitted,
			charges_enabled = EXCLUDED.charges_enabled,
			payouts_enabled = EXCLUDED.payouts_enabled,
			disabled_reason = EXCLUDED.disabled_reason,
			onboarding_url = EXCLUDED.onboarding_url,
			updated_at = EXCLUDED.updated_at
	`, row.UserID, row.StripeAccountID, row.Status, row.DetailsSubmitted, row.ChargesEnabled, row.PayoutsEnabled, nullStringValue(row.DisabledReason), nullStringValue(row.OnboardingURL), row.UpdatedAt)
	return err
}

func (s *paymentService) getPaymentIntentByOrderID(ctx context.Context, orderID string) (*paymentIntentRow, error) {
	var row paymentIntentRow
	if err := s.executor(ctx).GetContext(ctx, &row, `
		SELECT payment_intent_id, order_id, provider, provider_intent_id, checkout_url, amount_cents, currency, status, created_at, updated_at
		FROM payment_intents
		WHERE order_id = $1::BIGINT
	`, orderID); err != nil {
		return nil, err
	}
	return &row, nil
}

func (s *paymentService) upsertPaymentIntent(ctx context.Context, row paymentIntentRow) error {
	_, err := s.executor(ctx).ExecContext(ctx, `
		INSERT INTO payment_intents (
			payment_intent_id, order_id, provider, provider_intent_id, checkout_url, amount_cents, currency, status, created_at, updated_at
		) VALUES ($1::BIGINT,$2::BIGINT,$3,$4,$5,$6,$7,$8,$9,$10)
		ON CONFLICT (payment_intent_id) DO UPDATE SET
			provider_intent_id = EXCLUDED.provider_intent_id,
			checkout_url = EXCLUDED.checkout_url,
			amount_cents = EXCLUDED.amount_cents,
			currency = EXCLUDED.currency,
			status = EXCLUDED.status,
			updated_at = EXCLUDED.updated_at
	`, row.PaymentIntentID, row.OrderID, row.Provider, row.ProviderIntentID, row.CheckoutURL, row.AmountCents, row.Currency, row.Status, row.CreatedAt, row.UpdatedAt)
	return err
}

func (s *paymentService) updatePaymentIntentByOrderID(ctx context.Context, orderID, providerIntentID, status string) error {
	_, err := s.executor(ctx).ExecContext(ctx, `
		UPDATE payment_intents
		SET provider_intent_id = COALESCE(NULLIF($2, ''), provider_intent_id),
		    status = $3,
		    updated_at = now()
		WHERE order_id = $1::BIGINT
	`, orderID, providerIntentID, status)
	return err
}

func (s *paymentService) updateOrderPaymentIntent(ctx context.Context, orderID, paymentIntentID string) error {
	_, err := s.executor(ctx).ExecContext(ctx, `
		UPDATE orders
		SET payment_intent_id = $2::BIGINT,
		    status = 'payment_pending',
		    updated_at = now()
		WHERE order_id = $1::BIGINT
	`, orderID, paymentIntentID)
	return err
}

func (s *paymentService) updateOrderStatus(ctx context.Context, orderID, status string) error {
	_, err := s.executor(ctx).ExecContext(ctx, `
		UPDATE orders
		SET status = $2,
		    updated_at = now()
		WHERE order_id = $1::BIGINT
	`, orderID, status)
	return err
}

func (s *paymentService) createWebhookEvent(ctx context.Context, row webhookEventRow) error {
	_, err := s.executor(ctx).ExecContext(ctx, `
		INSERT INTO payment_webhook_events (
			event_id, provider, order_id, payment_intent_id, status, payload_json, created_at
		) VALUES ($1,$2,CAST(NULLIF(CAST($3 AS TEXT),'') AS BIGINT),CAST(NULLIF(CAST($4 AS TEXT),'') AS BIGINT),$5,$6,$7)
	`, row.EventID, row.Provider, nullStringValue(row.OrderID), nullStringValue(row.PaymentIntentID), row.Status, row.PayloadJSON, row.CreatedAt)
	return err
}

type receiptOrderRow struct {
	OrderID             string    `db:"order_id"`
	BuyerEmail          string    `db:"buyer_email"`
	GigTitle            string    `db:"gig_title"`
	PackageTier         string    `db:"package_tier"`
	PackageDescription  string    `db:"package_description"`
	PackageDeliveryDays int32     `db:"package_delivery_days"`
	PriceCents          int64     `db:"price_cents"`
	Currency            string    `db:"currency"`
	Status              string    `db:"status"`
	CreatedAt           time.Time `db:"created_at"`
}

func (s *paymentService) sendReceiptEmail(ctx context.Context, orderID string) error {
	var row receiptOrderRow
	if err := s.executor(ctx).GetContext(ctx, &row, `
		SELECT
			o.order_id,
			COALESCE(b.email, '') AS buyer_email,
			g.title AS gig_title,
			p.tier AS package_tier,
			p.description AS package_description,
			p.delivery_days AS package_delivery_days,
			p.price_cents AS price_cents,
			g.currency,
			o.status,
			o.created_at
		FROM orders o
		JOIN services g ON g.gig_id = o.gig_id
		JOIN packages p ON p.package_id = o.package_id
		LEFT JOIN users b ON b.user_id = o.buyer_id
		WHERE o.order_id = $1::BIGINT
	`, orderID); err != nil {
		return err
	}
	priceDisplay := fmt.Sprintf("%s %d.%02d", row.Currency, row.PriceCents/100, row.PriceCents%100)
	html, err := mailer.RenderTemplate("order_receipt.html", map[string]any{
		"buyer_email":           row.BuyerEmail,
		"order_id":              row.OrderID,
		"gig_title":             row.GigTitle,
		"package_tier":          row.PackageTier,
		"package_description":   row.PackageDescription,
		"package_delivery_days": row.PackageDeliveryDays,
		"price_display":         priceDisplay,
		"status":                row.Status,
	})
	if err != nil {
		return err
	}
	return mailer.SendEmail(row.BuyerEmail, "Your OFM order receipt for "+row.GigTitle, html, "text/html")
}

func (s *paymentService) webhookEventExists(ctx context.Context, eventID string) (bool, error) {
	var exists bool
	if err := s.executor(ctx).GetContext(ctx, &exists, `SELECT EXISTS (SELECT 1 FROM payment_webhook_events WHERE event_id = $1)`, eventID); err != nil {
		return false, err
	}
	return exists, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func nullStringValue(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return strings.TrimSpace(value)
}
