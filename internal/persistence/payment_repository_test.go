package persistence

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
)

func TestPaymentRepositoryProjectionUpserts(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	repo := NewPaymentRepository(New(sqlx.NewDb(db, "sqlmock")))

	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO connect_accounts")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpsertConnectAccount(context.Background(), ConnectAccountProjection{UserID: "u", StripeAccountID: "acct", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO payment_intents")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpsertPaymentIntent(context.Background(), PaymentIntentProjection{PaymentIntentID: "pi", OrderID: "o", Provider: "stripe", Currency: "USD", Status: "created"}); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO payment_webhook_events")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpsertPaymentWebhook(context.Background(), PaymentWebhookProjection{EventID: "evt", Provider: "stripe", Status: "received", PayloadJSON: "{}"}); err != nil {
		t.Fatal(err)
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO payment_releases")).WillReturnResult(sqlmock.NewResult(0, 1))
	if err := repo.UpsertPaymentRelease(context.Background(), PaymentReleaseProjection{PaymentReleaseID: "r", OrderID: "o", PaymentIntentID: "pi", SellerUserID: "u", Currency: "USD", IdempotencyKey: "id", Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
