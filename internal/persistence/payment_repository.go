package persistence

import (
	"context"
	"fmt"
)

// PaymentRepository owns payment projection writes shared by inbound Kafka
// events and any future monolith payment application paths.
type PaymentRepository struct{ exec SQLExecutor }

// ConnectAccountProjection contains canonical Connect account state.
type ConnectAccountProjection struct {
	UserID, StripeAccountID, Status, DisabledReason, OnboardingURL string
	CreatedAt, UpdatedAt                                           string
	DetailsSubmitted, ChargesEnabled, PayoutsEnabled               bool
}

// PaymentIntentProjection contains canonical payment intent state.
type PaymentIntentProjection struct {
	PaymentIntentID, OrderID, Provider, ProviderIntentID, CheckoutURL string
	CreatedAt, UpdatedAt                                              string
	AmountCents                                                       int64
	Currency, Status                                                  string
}

// UpsertCheckoutSession stores the public checkout URL associated with an order.
func (r *PaymentRepository) UpsertCheckoutSession(ctx context.Context, orderID, checkoutURL string) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_checkout_sessions (order_id,checkout_url,created_at,updated_at) VALUES ($1,$2,now(),now()) ON CONFLICT (order_id) DO UPDATE SET checkout_url=EXCLUDED.checkout_url,updated_at=now()`, orderID, checkoutURL)
	return err
}

// PaymentWebhookProjection contains a canonical provider webhook event.
type PaymentWebhookProjection struct {
	EventID, Provider, OrderID, PaymentIntentID, Status, PayloadJSON, CreatedAt string
}

// PaymentReleaseProjection contains canonical release state.
type PaymentReleaseProjection struct {
	PaymentReleaseID, OrderID, PaymentIntentID, SellerUserID   string
	AmountCents                                                int64
	FreelancerPercentage, CustomerPercentage                   int32
	FreelancerAmountCents, CustomerAmountCents                 int64
	Currency, IdempotencyKey, StripeTransferID, StripeRefundID string
	Status, FailureReason                                      string
	CreatedAt, UpdatedAt                                       string
}

// NewPaymentRepository constructs a payment repository over a store or tx.
func NewPaymentRepository(exec SQLExecutor) *PaymentRepository {
	if exec == nil {
		return nil
	}
	return &PaymentRepository{exec: exec}
}

// UpsertConnectAccount projects a canonical Connect account event.
func (r *PaymentRepository) UpsertConnectAccount(ctx context.Context, p ConnectAccountProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO connect_accounts (user_id,stripe_account_id,status,details_submitted,charges_enabled,payouts_enabled,disabled_reason,onboarding_url,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,COALESCE(NULLIF($9,'')::timestamptz,now()),COALESCE(NULLIF($10,'')::timestamptz,now())) ON CONFLICT (user_id) DO UPDATE SET stripe_account_id=EXCLUDED.stripe_account_id,status=EXCLUDED.status,details_submitted=EXCLUDED.details_submitted,charges_enabled=EXCLUDED.charges_enabled,payouts_enabled=EXCLUDED.payouts_enabled,disabled_reason=EXCLUDED.disabled_reason,onboarding_url=EXCLUDED.onboarding_url,updated_at=COALESCE(NULLIF(EXCLUDED.updated_at,'epoch'::timestamptz),connect_accounts.updated_at)`, p.UserID, p.StripeAccountID, p.Status, p.DetailsSubmitted, p.ChargesEnabled, p.PayoutsEnabled, p.DisabledReason, p.OnboardingURL, p.CreatedAt, p.UpdatedAt)
	return err
}

// UpsertPaymentIntent projects a canonical payment intent event.
func (r *PaymentRepository) UpsertPaymentIntent(ctx context.Context, p PaymentIntentProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO payment_intents (payment_intent_id,order_id,provider,provider_intent_id,checkout_url,amount_cents,currency,status,created_at,updated_at) VALUES ($1,CAST(NULLIF(CAST($2 AS TEXT),'') AS BIGINT),$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,COALESCE(NULLIF($9,'')::timestamptz,now()),COALESCE(NULLIF($10,'')::timestamptz,now())) ON CONFLICT (payment_intent_id) DO UPDATE SET provider_intent_id=EXCLUDED.provider_intent_id,checkout_url=EXCLUDED.checkout_url,amount_cents=EXCLUDED.amount_cents,currency=EXCLUDED.currency,status=EXCLUDED.status,updated_at=COALESCE(NULLIF(EXCLUDED.updated_at,'epoch'::timestamptz),payment_intents.updated_at)`, p.PaymentIntentID, p.OrderID, p.Provider, p.ProviderIntentID, p.CheckoutURL, p.AmountCents, p.Currency, p.Status, p.CreatedAt, p.UpdatedAt)
	return err
}

// UpsertPaymentWebhook projects a canonical provider webhook event.
func (r *PaymentRepository) UpsertPaymentWebhook(ctx context.Context, p PaymentWebhookProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO payment_webhook_events (event_id,provider,order_id,payment_intent_id,status,payload_json,created_at) VALUES ($1,NULLIF($2,''),CAST(NULLIF(CAST($3 AS TEXT),'') AS BIGINT),CAST(NULLIF(CAST($4 AS TEXT),'') AS BIGINT),$5,$6,COALESCE(NULLIF($7,'')::timestamptz,now())) ON CONFLICT (event_id) DO UPDATE SET provider=EXCLUDED.provider,order_id=EXCLUDED.order_id,payment_intent_id=EXCLUDED.payment_intent_id,status=EXCLUDED.status,payload_json=EXCLUDED.payload_json`, p.EventID, p.Provider, p.OrderID, p.PaymentIntentID, p.Status, p.PayloadJSON, p.CreatedAt)
	return err
}

// UpsertPaymentRelease projects a canonical payment release event.
func (r *PaymentRepository) UpsertPaymentRelease(ctx context.Context, p PaymentReleaseProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO payment_releases (payment_release_id,order_id,payment_intent_id,seller_user_id,amount_cents,currency,freelancer_percentage,customer_percentage,freelancer_amount_cents,customer_amount_cents,idempotency_key,stripe_transfer_id,stripe_refund_id,status,failure_reason,created_at,updated_at) VALUES ($1,CAST(NULLIF(CAST($2 AS TEXT),'') AS BIGINT),CAST(NULLIF(CAST($3 AS TEXT),'') AS BIGINT),$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,''),NULLIF($13,''),$14,$15,COALESCE(NULLIF($16,'')::timestamptz,now()),COALESCE(NULLIF($17,'')::timestamptz,now())) ON CONFLICT (payment_release_id) DO UPDATE SET amount_cents=EXCLUDED.amount_cents,currency=EXCLUDED.currency,freelancer_percentage=EXCLUDED.freelancer_percentage,customer_percentage=EXCLUDED.customer_percentage,freelancer_amount_cents=EXCLUDED.freelancer_amount_cents,customer_amount_cents=EXCLUDED.customer_amount_cents,stripe_transfer_id=COALESCE(EXCLUDED.stripe_transfer_id,payment_releases.stripe_transfer_id),stripe_refund_id=COALESCE(EXCLUDED.stripe_refund_id,payment_releases.stripe_refund_id),status=EXCLUDED.status,failure_reason=EXCLUDED.failure_reason,updated_at=COALESCE(NULLIF(EXCLUDED.updated_at,'epoch'::timestamptz),payment_releases.updated_at)`, p.PaymentReleaseID, p.OrderID, p.PaymentIntentID, p.SellerUserID, p.AmountCents, p.Currency, p.FreelancerPercentage, p.CustomerPercentage, p.FreelancerAmountCents, p.CustomerAmountCents, p.IdempotencyKey, p.StripeTransferID, p.StripeRefundID, p.Status, p.FailureReason, p.CreatedAt, p.UpdatedAt)
	return err
}

// DeleteProjection removes a deactivated payment aggregate row.
func (r *PaymentRepository) DeleteProjection(ctx context.Context, table, idColumn, id string) error {
	allowed := map[string]string{
		"payment_intents":        "payment_intent_id",
		"payment_releases":       "payment_release_id",
		"payment_webhook_events": "event_id",
		"connect_accounts":       "user_id",
	}
	if allowed[table] != idColumn {
		return fmt.Errorf("unsupported payment projection delete %s.%s", table, idColumn)
	}
	_, err := r.exec.ExecContext(ctx, `DELETE FROM `+table+` WHERE `+idColumn+`=$1`, id)
	return err
}

// SagaProjectionRepository owns durable migration-saga projection rows.
type SagaProjectionRepository struct{ exec SQLExecutor }

// OrderSagaSessionProjection contains the durable order-saga snapshot fields.
type OrderSagaSessionProjection struct {
	SagaID, OrderID, BuyerID, SellerID, SellerUsername, BuyerEmail string
	RealtimeConnectionID, GigID, GigTitle, PictureFileID           string
	PackageID, PackageTier, PackageDescription, Currency, Status   string
	PackageDeliveryDays                                            int
	PriceCents                                                     int64
	CreatedAt, UpdatedAt                                           string
}

// OrderSagaStepProjection contains retry and lock state for one saga step.
type OrderSagaStepProjection struct {
	SagaID, StepKey, Status, NextAttemptAt, LockedUntil, LastError, IdempotencyKey string
	Attempt, MaxAttempts                                                           int
	CreatedAt, UpdatedAt                                                           string
}

// RegistrationSagaSessionProjection contains the registration session state.
type RegistrationSagaSessionProjection struct {
	SessionID, ClientID, UserID, Email, Username, Status string
	CreatedAt, UpdatedAt                                 string
}

// RegistrationSagaStepProjection contains one registration step state.
type RegistrationSagaStepProjection struct {
	SessionID, StepKey, Status, CreatedAt, UpdatedAt string
}

// NewSagaProjectionRepository constructs a saga projection repository.
func NewSagaProjectionRepository(exec SQLExecutor) *SagaProjectionRepository {
	if exec == nil {
		return nil
	}
	return &SagaProjectionRepository{exec: exec}
}

// UpsertRegistration stores the newest registration saga snapshot.
func (r *SagaProjectionRepository) UpsertRegistration(ctx context.Context, id, status string, payload []byte, version int64) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO registration_saga_projection (registration_id,status,payload,aggregate_version,updated_at) VALUES ($1,$2,$3,$4,now()) ON CONFLICT (registration_id) DO UPDATE SET status=EXCLUDED.status,payload=EXCLUDED.payload,aggregate_version=EXCLUDED.aggregate_version,updated_at=now() WHERE registration_saga_projection.aggregate_version < EXCLUDED.aggregate_version`, id, status, payload, version)
	return err
}

// UpsertOrder stores the newest order saga snapshot.
func (r *SagaProjectionRepository) UpsertOrder(ctx context.Context, id, status string, payload []byte, version int64) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_saga_projection (order_id,status,payload,aggregate_version,updated_at) VALUES ($1,$2,$3,$4,now()) ON CONFLICT (order_id) DO UPDATE SET status=EXCLUDED.status,payload=EXCLUDED.payload,aggregate_version=EXCLUDED.aggregate_version,updated_at=now() WHERE order_saga_projection.aggregate_version < EXCLUDED.aggregate_version`, id, status, payload, version)
	return err
}

// UpsertOrderSagaSession projects the service-owned order-saga session row.
func (r *SagaProjectionRepository) UpsertOrderSagaSession(ctx context.Context, p OrderSagaSessionProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_saga_sessions (saga_id,order_id,buyer_id,seller_id,seller_username,buyer_email,realtime_connection_id,gig_id,gig_title,picture_file_id,package_id,package_tier,package_description,package_delivery_days,price_cents,currency,status,created_at,updated_at) VALUES (NULLIF($1,'')::bigint,NULLIF($2,'')::bigint,NULLIF($3,'')::bigint,NULLIF($4,'')::bigint,$5,$6,$7,NULLIF($8,'')::bigint,$9,NULLIF($10,'')::bigint,NULLIF($11,'')::bigint,$12,$13,$14,$15,$16,$17,NULLIF($18,'')::timestamptz,NULLIF($19,'')::timestamptz) ON CONFLICT (saga_id) DO UPDATE SET order_id=EXCLUDED.order_id,buyer_id=EXCLUDED.buyer_id,seller_id=EXCLUDED.seller_id,seller_username=EXCLUDED.seller_username,buyer_email=EXCLUDED.buyer_email,realtime_connection_id=EXCLUDED.realtime_connection_id,gig_id=EXCLUDED.gig_id,gig_title=EXCLUDED.gig_title,picture_file_id=EXCLUDED.picture_file_id,package_id=EXCLUDED.package_id,package_tier=EXCLUDED.package_tier,package_description=EXCLUDED.package_description,package_delivery_days=EXCLUDED.package_delivery_days,price_cents=EXCLUDED.price_cents,currency=EXCLUDED.currency,status=EXCLUDED.status,updated_at=COALESCE(EXCLUDED.updated_at,now())`, p.SagaID, p.OrderID, p.BuyerID, p.SellerID, p.SellerUsername, p.BuyerEmail, p.RealtimeConnectionID, p.GigID, p.GigTitle, p.PictureFileID, p.PackageID, p.PackageTier, p.PackageDescription, p.PackageDeliveryDays, p.PriceCents, p.Currency, p.Status, p.CreatedAt, p.UpdatedAt)
	return err
}

// UpsertOrderSagaStep projects one service-owned retry/lock state row.
func (r *SagaProjectionRepository) UpsertOrderSagaStep(ctx context.Context, p OrderSagaStepProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO order_saga_steps (saga_id,step_key,status,attempt,max_attempts,next_attempt_at,locked_until,last_error,idempotency_key,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,NULLIF($6,'')::timestamptz,NULLIF($7,'')::timestamptz,$8,$9,NULLIF($10,'')::timestamptz,NULLIF($11,'')::timestamptz) ON CONFLICT (saga_id,step_key) DO UPDATE SET status=EXCLUDED.status,attempt=EXCLUDED.attempt,max_attempts=EXCLUDED.max_attempts,next_attempt_at=EXCLUDED.next_attempt_at,locked_until=EXCLUDED.locked_until,last_error=EXCLUDED.last_error,idempotency_key=EXCLUDED.idempotency_key,updated_at=EXCLUDED.updated_at`, p.SagaID, p.StepKey, p.Status, p.Attempt, p.MaxAttempts, p.NextAttemptAt, p.LockedUntil, p.LastError, p.IdempotencyKey, p.CreatedAt, p.UpdatedAt)
	return err
}

// DeleteOrderSagaSession removes a deactivated order-saga session projection.
func (r *SagaProjectionRepository) DeleteOrderSagaSession(ctx context.Context, sagaID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM order_saga_sessions WHERE saga_id=$1`, sagaID)
	return err
}

// DeleteOrderSagaStep removes a deactivated order-saga step projection.
func (r *SagaProjectionRepository) DeleteOrderSagaStep(ctx context.Context, sagaID, stepKey string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM order_saga_steps WHERE saga_id=$1 AND step_key=$2`, sagaID, stepKey)
	return err
}

// UpsertRegistrationSagaSession projects a service-owned registration row.
func (r *SagaProjectionRepository) UpsertRegistrationSagaSession(ctx context.Context, p RegistrationSagaSessionProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO registration_saga_sessions (session_id,client_id,user_id,email,username,status,created_at,updated_at) VALUES (NULLIF($1,'')::bigint,NULLIF($2,'')::bigint,NULLIF($3,'')::bigint,$4,$5,$6,NULLIF($7,'')::timestamptz,NULLIF($8,'')::timestamptz) ON CONFLICT (session_id) DO UPDATE SET client_id=COALESCE(EXCLUDED.client_id,registration_saga_sessions.client_id),user_id=COALESCE(EXCLUDED.user_id,registration_saga_sessions.user_id),email=COALESCE(NULLIF(EXCLUDED.email,''),registration_saga_sessions.email),username=COALESCE(NULLIF(EXCLUDED.username,''),registration_saga_sessions.username),status=COALESCE(NULLIF(EXCLUDED.status,''),registration_saga_sessions.status),created_at=COALESCE(EXCLUDED.created_at,registration_saga_sessions.created_at),updated_at=COALESCE(EXCLUDED.updated_at,registration_saga_sessions.updated_at)`, p.SessionID, p.ClientID, p.UserID, p.Email, p.Username, p.Status, p.CreatedAt, p.UpdatedAt)
	return err
}

// UpsertRegistrationSagaStep projects one registration step row.
func (r *SagaProjectionRepository) UpsertRegistrationSagaStep(ctx context.Context, p RegistrationSagaStepProjection) error {
	_, err := r.exec.ExecContext(ctx, `INSERT INTO registration_saga_steps (session_id,step_key,status,created_at,updated_at) VALUES (NULLIF($1,'')::bigint,$2,$3,NULLIF($4,'')::timestamptz,NULLIF($5,'')::timestamptz) ON CONFLICT (session_id,step_key) DO UPDATE SET status=COALESCE(NULLIF(EXCLUDED.status,''),registration_saga_steps.status),updated_at=COALESCE(EXCLUDED.updated_at,registration_saga_steps.updated_at)`, p.SessionID, p.StepKey, p.Status, p.CreatedAt, p.UpdatedAt)
	return err
}

// DeleteRegistrationSagaSession removes a deactivated registration session.
func (r *SagaProjectionRepository) DeleteRegistrationSagaSession(ctx context.Context, sessionID string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM registration_saga_sessions WHERE session_id=$1`, sessionID)
	return err
}

// DeleteRegistrationSagaStep removes a deactivated registration step.
func (r *SagaProjectionRepository) DeleteRegistrationSagaStep(ctx context.Context, sessionID, stepKey string) error {
	_, err := r.exec.ExecContext(ctx, `DELETE FROM registration_saga_steps WHERE session_id=$1 AND step_key=$2`, sessionID, stepKey)
	return err
}
