package service

import (
	"context"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jmoiron/sqlx"
	"ofm_backend/internal/persistence"
)

func TestSettleFakePaymentRequiresFakeStripeEnabled(t *testing.T) {
	t.Setenv("STRIPE_FAKE_ENABLED", "false")
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := &paymentService{db: sqlx.NewDb(db, "sqlmock")}
	err = svc.SettleFakePayment(context.Background(), SettleFakePaymentCommand{EventID: "evt-1", OrderID: "12", PaymentIntentID: "34"})
	if err == nil {
		t.Fatal("expected fake settlement to be rejected when fake Stripe is disabled")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestSettleFakePaymentPersistsWebhookAndConfirmsOrderAtomically(t *testing.T) {
	t.Setenv("STRIPE_FAKE_ENABLED", "true")
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	xdb := sqlx.NewDb(db, "sqlmock")
	ids, err := persistence.NewNumericIDResolver(xdb)
	if err != nil {
		t.Fatal(err)
	}
	svc := &paymentService{db: xdb, ids: ids}
	mock.ExpectBegin()
	mock.ExpectQuery(`SELECT payment_intent_id FROM payment_intents WHERE payment_intent_id=\$1 AND order_id=\$2 FOR UPDATE`).
		WithArgs(int64(34), int64(12)).WillReturnRows(sqlmock.NewRows([]string{"payment_intent_id"}).AddRow(34))
	mock.ExpectExec(`INSERT INTO payment_webhook_events`).WithArgs("evt-1", int64(12), int64(34), paymentStatusPaid, sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE payment_intents SET status=\$1,updated_at=now\(\) WHERE payment_intent_id=\$2 AND order_id=\$3`).
		WithArgs(paymentStatusPaid, int64(34), int64(12)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`UPDATE orders SET status='confirmed',updated_at=now\(\) WHERE order_id=\$1 AND status IN \('payment_pending','confirmed'\)`).
		WithArgs(int64(12)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := svc.SettleFakePayment(context.Background(), SettleFakePaymentCommand{EventID: "evt-1", OrderID: "12", PaymentIntentID: "34"}); err != nil {
		t.Fatalf("SettleFakePayment() error = %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}
