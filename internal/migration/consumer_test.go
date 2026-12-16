package migration

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"github.com/segmentio/kafka-go"
	"ofm_backend/internal/persistence"
)

func testConsumer(t *testing.T) (*Consumer, sqlmock.Sqlmock, func()) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatal(err)
	}
	return &Consumer{db: persistence.New(sqlx.NewDb(db, "sqlmock"))}, mock, func() { _ = db.Close() }
}

func expectUnmappedProjectionIdentity(mock sqlmock.Sqlmock, entity, uuidID string, legacyID int64) {
	lookup := regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid")
	mock.ExpectQuery(lookup).WithArgs(entity, uuidID).WillReturnError(sql.ErrNoRows)
	mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_xact_lock(hashtextextended($1, 0))")).
		WithArgs(entity + ":" + uuidID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(lookup).WithArgs(entity, uuidID).WillReturnError(sql.ErrNoRows)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_id_mapping")).
		WithArgs(entity, uuidID).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(lookup).WithArgs(entity, uuidID).
		WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(legacyID))
}

func TestEntityTypeCanonicalizesAggregateAliases(t *testing.T) {
	cases := map[string]string{
		"users": "user", "gigs": "gig", "orders": "order",
		"gig_package": "package", "payment_intents": "payment_intent",
		"connect_accounts": "connect_account",
	}
	for aggregate, expected := range cases {
		if got := entityType(aggregate, ""); got != expected {
			t.Fatalf("entityType(%q) = %q, want %q", aggregate, got, expected)
		}
	}
}

func TestIsDependencyFailureRecognizesMissingProjectionRows(t *testing.T) {
	if !isDependencyFailure(fmt.Errorf("resolve chat message participants: %w", sql.ErrNoRows)) {
		t.Fatal("missing projected chat/order context must be deferred instead of blocking its Kafka partition")
	}
}

func TestConsumerDoesNotDropOffsetsAfterProjectionFailures(t *testing.T) {
	data, err := os.ReadFile("consumer.go")
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	if strings.Contains(source, "dropped after retries") {
		t.Fatal("consumer must not commit and drop a canonical event after a fixed retry count")
	}
	if !strings.Contains(source, "case <-ctx.Done()") {
		t.Fatal("consumer retry loop must remain cancellable")
	}
}

type recordingProjector struct {
	called bool
}

func (p *recordingProjector) Project(*sqlx.Tx, events.Envelope) error {
	p.called = true
	return nil
}

func TestConsumerDelegatesProjectionToRepositoryBoundary(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	p := &recordingProjector{}
	c.projector = p
	expectClaim(mock, 1)
	mock.ExpectCommit()
	if err := c.process(context.Background(), testEvent(events.UserProfileUpdated)); err != nil {
		t.Fatal(err)
	}
	if !p.called {
		t.Fatal("expected consumer to delegate to projector")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsFallbackOrderContextOutsideMappingOnlyMode(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	p := &recordingProjector{}
	c.projector = p
	event := events.Envelope{
		EventID:       "order-context-full-mode",
		EventType:     "order-service.orders.changed",
		AggregateType: "orders",
		AggregateID:   "11111111-1111-7111-8111-111111111111",
		SourceService: "order-service",
		Payload:       json.RawMessage(`{"order_id":"11111111-1111-7111-8111-111111111111","buyer_id":"22222222-2222-7222-8222-222222222222","seller_id":"33333333-3333-7333-8333-333333333333","gig_id":"44444444-4444-7444-8444-444444444444","package_id":"55555555-5555-7555-8555-555555555555","status":"payment_pending"}`),
	}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	for i, identity := range []struct{ entity, id string }{
		{"gig", "44444444-4444-7444-8444-444444444444"},
		{"order", "11111111-1111-7111-8111-111111111111"},
		{"package", "55555555-5555-7555-8555-555555555555"},
		{"user", "22222222-2222-7222-8222-222222222222"},
		{"user", "33333333-3333-7333-8333-333333333333"},
	} {
		expectUnmappedProjectionIdentity(mock, identity.entity, identity.id, int64(100+i))
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_recovery_order_context")).WithArgs(int64(101), int64(103), int64(104), int64(100), int64(102), "payment_pending").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if !p.called {
		t.Fatal("expected normal order projection to run after recovery context is stored")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsLiveGigChildren(t *testing.T) {
	databaseURL := os.Getenv("MIGRATION_LIVE_DATABASE_URL")
	brokers := os.Getenv("MIGRATION_LIVE_KAFKA_BROKERS")
	if databaseURL == "" || brokers == "" {
		t.Skip("set MIGRATION_LIVE_DATABASE_URL and MIGRATION_LIVE_KAFKA_BROKERS for live projection verification")
	}
	db, err := sqlx.Connect("pgx", databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	consumer := &Consumer{db: persistence.New(db)}
	for _, topic := range []string{
		"migration.gig-service.gig_packages.changed",
		"migration.gig-service.gig_questions.changed",
		"migration.gig-service.gig_media.changed",
	} {
		dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
		reader, dialErr := kafka.DialLeader(dialCtx, "tcp", brokers, topic, 0)
		dialCancel()
		if dialErr != nil {
			t.Fatalf("dial %s: %v", topic, dialErr)
		}
		lastOffset, offsetErr := reader.ReadLastOffset()
		if offsetErr != nil || lastOffset <= 0 {
			t.Fatalf("read latest offset %s: offset=%d err=%v", topic, lastOffset, offsetErr)
		}
		if _, offsetErr = reader.Seek(lastOffset-1, 0); offsetErr != nil {
			t.Fatalf("seek latest %s: %v", topic, offsetErr)
		}
		_ = reader.SetReadDeadline(time.Now().Add(5 * time.Second))
		message, readErr := reader.ReadMessage(10 << 20)
		_ = reader.Close()
		if readErr != nil {
			t.Fatalf("read %s: %v", topic, readErr)
		}
		if err := consumer.process(context.Background(), message.Value); err != nil {
			t.Fatalf("project %s: %v", topic, err)
		}
	}
	checks := []struct {
		table string
		want  int
	}{
		{table: "processed_events", want: 3},
		{table: "migration_event_payloads", want: 3},
	}
	for _, check := range checks {
		var count int
		query := "SELECT COUNT(*) FROM " + check.table
		if err := db.Get(&count, query); err != nil {
			t.Fatal(err)
		}
		if count != check.want {
			t.Fatalf("%s row count = %d, want %d", check.table, count, check.want)
		}
	}
}

func TestConsumerProjectsLivePaymentEvents(t *testing.T) {
	databaseURL := os.Getenv("MIGRATION_LIVE_PAYMENT_DATABASE_URL")
	brokers := os.Getenv("MIGRATION_LIVE_PAYMENT_KAFKA_BROKERS")
	if databaseURL == "" || brokers == "" {
		t.Skip("set MIGRATION_LIVE_PAYMENT_DATABASE_URL and MIGRATION_LIVE_PAYMENT_KAFKA_BROKERS for live payment projection verification")
	}
	db, err := sqlx.Connect("pgx", databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	consumer := &Consumer{db: persistence.New(db)}
	for _, topic := range []string{
		"migration.payment-service.payment_webhook_events.changed",
		"migration.payment-service.payment_releases.changed",
	} {
		dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
		reader, dialErr := kafka.DialLeader(dialCtx, "tcp", brokers, topic, 0)
		dialCancel()
		if dialErr != nil {
			t.Fatalf("dial %s: %v", topic, dialErr)
		}
		lastOffset, offsetErr := reader.ReadLastOffset()
		if offsetErr != nil || lastOffset <= 0 {
			t.Fatalf("read latest offset %s: offset=%d err=%v", topic, lastOffset, offsetErr)
		}
		if _, offsetErr = reader.Seek(lastOffset-1, 0); offsetErr != nil {
			t.Fatalf("seek latest %s: %v", topic, offsetErr)
		}
		_ = reader.SetReadDeadline(time.Now().Add(5 * time.Second))
		message, readErr := reader.ReadMessage(10 << 20)
		_ = reader.Close()
		if readErr != nil {
			t.Fatalf("read %s: %v", topic, readErr)
		}
		if err := consumer.process(context.Background(), message.Value); err != nil {
			t.Fatalf("project %s: %v", topic, err)
		}
	}
	for _, check := range []struct {
		table string
		want  int
	}{
		{table: "processed_events", want: 2},
		{table: "payment_webhook_events", want: 1},
		{table: "payment_releases", want: 1},
	} {
		var count int
		if err := db.Get(&count, "SELECT COUNT(*) FROM "+check.table); err != nil {
			t.Fatal(err)
		}
		if count != check.want {
			t.Fatalf("%s row count = %d, want %d", check.table, count, check.want)
		}
	}
}

func testEvent(kind string) []byte {
	event := events.Envelope{EventID: "11111111-1111-1111-1111-111111111111", EventType: kind, SchemaVersion: 1, AggregateType: "user", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "user-service", OccurredAt: time.Unix(1, 0).UTC(), Payload: json.RawMessage(`{"user_id":"22222222-2222-2222-2222-222222222222","username":"alex","first_name":"Alex","last_name":"Doe"}`)}
	raw, _ := json.Marshal(event)
	return raw
}

func expectClaim(mock sqlmock.Sqlmock, rows int64) {
	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO processed_events")).WillReturnResult(sqlmock.NewResult(0, rows))
}

func TestConsumerSkipsDuplicateEvent(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	expectClaim(mock, 0)
	mock.ExpectCommit()
	if err := c.process(context.Background(), testEvent(events.UserProfileUpdated)); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsNewUserEventInSameTransaction(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO users")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), testEvent(events.UserProfileCreated)); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerDeactivatesUserProfileWithoutDeletingHistory(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET is_active=false,status='deactivated'")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), testEvent(events.UserProfileDeactivated)); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerPersistsUnmappedCanonicalEventPayload(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{
		EventID: "99999999-9999-9999-9999-999999999999", EventType: events.RegistrationStarted,
		SchemaVersion: 1, AggregateType: "registration", AggregateID: "22222222-2222-2222-2222-222222222222",
		SourceService: "registration-saga-service", OccurredAt: time.Unix(1, 0).UTC(),
		Payload: json.RawMessage(`{"registration_id":"22222222-2222-2222-2222-222222222222"}`),
	}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_event_payloads")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsChatEvent(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", EventType: "chat-service.chat.changed", SchemaVersion: 1, AggregateType: "chat", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "chat-service", Payload: json.RawMessage(`{"order_id":"22222222-2222-2222-2222-222222222222","buyer_id":"33333333-3333-3333-3333-333333333333","seller_id":"44444444-4444-4444-4444-444444444444","status":"open"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO chats_by_order")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsFileEvent(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", EventType: "file-service.files.changed", SchemaVersion: 1, AggregateType: "file", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "file-service", Payload: json.RawMessage(`{"owner_id":"33333333-3333-3333-3333-333333333333","filename":"a.txt","content_type":"text/plain","bucket":"files","storage_path":"a.txt","size_bytes":1}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO files")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsRegistrationSagaState(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "cccccccc-cccc-cccc-cccc-cccccccccccc", EventType: "registration-saga-service.registration.changed", AggregateType: "registration", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "registration-saga-service", Payload: json.RawMessage(`{"status":"pending"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO registration_saga_projection")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsRegistrationSagaSourceShapedRows(t *testing.T) {
	cases := []struct {
		name, payload, query string
	}{
		{"session", `{"session_id":"session-1","client_id":"client-1","user_id":"user-1","email":"user@example.test","username":"user","status":"pending","created_at":"2026-08-08T20:00:00Z","updated_at":"2026-08-08T20:00:00Z"}`, "INSERT INTO registration_saga_sessions"},
		{"step", `{"session_id":"session-1","step_key":"create_auth","status":"completed","created_at":"2026-08-08T20:00:00Z","updated_at":"2026-08-08T20:00:00Z"}`, "INSERT INTO registration_saga_steps"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, mock, closeDB := testConsumer(t)
			defer closeDB()
			event := events.Envelope{EventID: "registration-source-" + tc.name, EventType: "registration-saga-service.registration.changed", AggregateType: "registration", AggregateID: "session-1", SourceService: "registration-saga-service", Payload: json.RawMessage(tc.payload)}
			raw, _ := json.Marshal(event)
			expectClaim(mock, 1)
			if tc.name == "session" {
				lookup := regexp.QuoteMeta("SELECT legacy_id FROM migration_id_mapping WHERE entity_type=$1 AND uuid_id=$2::uuid")
				mock.ExpectQuery(lookup).WithArgs("registration_client", sqlmock.AnyArg()).WillReturnError(sql.ErrNoRows)
				mock.ExpectExec(regexp.QuoteMeta(`SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`)).WithArgs(sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectQuery(lookup).WithArgs("registration_client", sqlmock.AnyArg()).WillReturnError(sql.ErrNoRows)
				mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_id_mapping")).WithArgs("registration_client", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
				mock.ExpectQuery(lookup).WithArgs("registration_client", sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"legacy_id"}).AddRow(int64(101)))
			}
			if tc.name == "step" {
				mock.ExpectExec(regexp.QuoteMeta("INSERT INTO registration_saga_sessions")).WillReturnResult(sqlmock.NewResult(0, 1))
			}
			mock.ExpectExec(regexp.QuoteMeta(tc.query)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			if err := c.process(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConsumerProjectsOrderSagaState(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "dddddddd-dddd-dddd-dddd-dddddddddddd", EventType: "order-saga-service.order_saga.changed", AggregateType: "order", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "order-saga-service", Payload: json.RawMessage(`{"status":"confirmed"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO order_saga_projection")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsOrderSagaSourceShapedRows(t *testing.T) {
	cases := []struct {
		name, payload, query string
	}{
		{"session", `{"saga_id":"saga-1","order_id":"order-1","buyer_id":"buyer-1","seller_id":"seller-1","seller_username":"seller","buyer_email":"buyer@example.test","gig_id":"gig-1","package_id":"package-1","status":"started","created_at":"2026-08-08T20:00:00Z","updated_at":"2026-08-08T20:00:00Z"}`, "INSERT INTO order_saga_sessions"},
		{"step", `{"saga_id":"saga-1","order_id":"order-1","step_key":"create_order","status":"completed","attempt":1,"max_attempts":3,"idempotency_key":"idem-1","created_at":"2026-08-08T20:00:00Z","updated_at":"2026-08-08T20:00:00Z"}`, "INSERT INTO order_saga_steps"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, mock, closeDB := testConsumer(t)
			defer closeDB()
			event := events.Envelope{EventID: "saga-" + tc.name, EventType: "order-saga-service.order_saga.changed", AggregateType: "order_saga", AggregateID: "order-1", SourceService: "order-saga-service", Payload: json.RawMessage(tc.payload)}
			raw, _ := json.Marshal(event)
			expectClaim(mock, 1)
			mock.ExpectExec(regexp.QuoteMeta(tc.query)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			if err := c.process(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConsumerDeletesOrderSagaSourceShapedRows(t *testing.T) {
	cases := []struct {
		name, payload, query string
	}{
		{"session", `{"saga_id":"saga-1","order_id":"order-1"}`, "DELETE FROM order_saga_sessions"},
		{"step", `{"saga_id":"saga-1","order_id":"order-1","step_key":"create_order"}`, "DELETE FROM order_saga_steps"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, mock, closeDB := testConsumer(t)
			defer closeDB()
			event := events.Envelope{EventID: "delete-saga-" + tc.name, EventType: "order-saga-service.order_saga.changed", Operation: "deactivated", AggregateType: "order_saga", AggregateID: "order-1", SourceService: "order-saga-service", Payload: json.RawMessage(tc.payload)}
			raw, _ := json.Marshal(event)
			expectClaim(mock, 1)
			mock.ExpectExec(regexp.QuoteMeta(tc.query)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			if err := c.process(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConsumerProjectsAuthCredentialsInSameTransaction(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{
		EventID:       "77777777-7777-7777-7777-777777777777",
		EventType:     "auth.credentials.created",
		SchemaVersion: 1,
		AggregateType: "auth",
		AggregateID:   "88888888-8888-8888-8888-888888888888",
		SourceService: "auth-service",
		Payload:       json.RawMessage(`{"user_id":"88888888-8888-8888-8888-888888888888","email":"auth@example.test","username":"auth-user"}`),
	}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO auth_credentials")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO users")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerDeactivatesServiceAndLegacyAuthProjections(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{
		EventID: "99999999-9999-9999-9999-999999999998", EventType: "auth.credentials.deactivated",
		Operation: "deactivated", SchemaVersion: 1, AggregateType: "auth",
		AggregateID: "88888888-8888-8888-8888-888888888888", SourceService: "auth-service",
		Payload: json.RawMessage(`{"user_id":"88888888-8888-8888-8888-888888888888"}`),
	}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("UPDATE auth_credentials")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("UPDATE users SET is_active=false")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsAuthVerificationAndRefreshTokens(t *testing.T) {
	cases := []struct {
		name, eventType, table, payload string
	}{
		{"verification", "auth-service.email_verification_codes.changed", "email_verification_codes", `{"email_verification_code_id":"11111111-1111-1111-1111-111111111111","user_id":"22222222-2222-2222-2222-222222222222","token_hash":"hash","expires_at":"2026-08-08T22:00:00Z"}`},
		{"refresh", "auth-service.refresh_tokens.changed", "refresh_tokens", `{"refresh_token_id":"33333333-3333-3333-3333-333333333333","user_id":"22222222-2222-2222-2222-222222222222","token_hash":"hash","expires_at":"2026-08-08T22:00:00Z"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, mock, closeDB := testConsumer(t)
			defer closeDB()
			event := events.Envelope{EventID: tc.name + "-event", EventType: tc.eventType, AggregateType: "auth", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "auth-service", Payload: json.RawMessage(tc.payload)}
			raw, _ := json.Marshal(event)
			expectClaim(mock, 1)
			mock.ExpectExec(regexp.QuoteMeta("INSERT INTO " + tc.table)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			if err := c.process(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConsumerProjectsAuthUserRole(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "role-event", EventType: "auth-service.auth_user_roles.changed", AggregateType: "auth", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "auth-service", Payload: json.RawMessage(`{"user_id":"22222222-2222-2222-2222-222222222222","role":"admin"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO auth_user_roles")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerRollsBackMarkerWhenProjectionFails(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO users")).WillReturnError(errors.New("projection failed"))
	mock.ExpectRollback()
	if err := c.process(context.Background(), testEvent(events.UserProfileCreated)); err == nil {
		t.Fatal("expected projection error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerRejectsOutOfOrderAggregateVersion(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "33333333-3333-3333-3333-333333333333", EventType: events.UserProfileUpdated, SchemaVersion: 1, AggregateType: "user", AggregateID: "22222222-2222-2222-2222-222222222222", AggregateVersion: 3, SourceService: "user-service", Payload: json.RawMessage(`{"user_id":"22222222-2222-2222-2222-222222222222"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	query := mock.ExpectQuery(regexp.QuoteMeta("SELECT COALESCE(MAX(aggregate_version), 0)"))
	query.WithArgs(event.AggregateType, event.AggregateID, event.EventID)
	query.WillReturnRows(sqlmock.NewRows([]string{"coalesce"}).AddRow(1))
	mock.ExpectRollback()
	if err := c.process(context.Background(), raw); err == nil {
		t.Fatal("expected out-of-order version error")
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsOrderAggregate(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "44444444-4444-4444-4444-444444444444", EventType: "order-service.orders.changed", SchemaVersion: 1, AggregateType: "orders", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "order-service", Payload: json.RawMessage(`{"order_id":"22222222-2222-2222-2222-222222222222","saga_id":"33333333-3333-3333-3333-333333333333","buyer_id":"55555555-5555-5555-5555-555555555555","seller_id":"66666666-6666-6666-6666-666666666666","gig_id":"77777777-7777-7777-7777-777777777777","package_id":"88888888-8888-8888-8888-888888888888","status":"requirements_pending","idempotency_key":"idem-1"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	for i, identity := range []struct{ entity, id string }{
		{"gig", "77777777-7777-7777-7777-777777777777"},
		{"order", "22222222-2222-2222-2222-222222222222"},
		{"package", "88888888-8888-8888-8888-888888888888"},
		{"user", "55555555-5555-5555-5555-555555555555"},
		{"user", "66666666-6666-6666-6666-666666666666"},
	} {
		expectUnmappedProjectionIdentity(mock, identity.entity, identity.id, int64(100+i))
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_recovery_order_context")).WithArgs(int64(101), int64(103), int64(104), int64(100), int64(102), "requirements_pending").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO orders")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsFundedOrderAsConfirmedForMonolithFallback(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	orderID := "22222222-2222-2222-2222-222222222222"
	event := events.Envelope{EventID: "46464646-4646-4646-4646-464646464646", EventType: "order-service.orders.changed", SchemaVersion: 1, AggregateType: "orders", AggregateID: orderID, SourceService: "order-service", Payload: json.RawMessage(`{"order_id":"22222222-2222-2222-2222-222222222222","saga_id":"33333333-3333-3333-3333-333333333333","buyer_id":"55555555-5555-5555-5555-555555555555","seller_id":"66666666-6666-6666-6666-666666666666","gig_id":"77777777-7777-7777-7777-777777777777","package_id":"88888888-8888-8888-8888-888888888888","status":"funded","idempotency_key":"idem-funded"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	for i, identity := range []struct{ entity, id string }{
		{"gig", "77777777-7777-7777-7777-777777777777"},
		{"order", orderID},
		{"package", "88888888-8888-8888-8888-888888888888"},
		{"user", "55555555-5555-5555-5555-555555555555"},
		{"user", "66666666-6666-6666-6666-666666666666"},
	} {
		expectUnmappedProjectionIdentity(mock, identity.entity, identity.id, int64(200+i))
	}
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_recovery_order_context")).WithArgs(int64(201), int64(203), int64(204), int64(200), int64(202), "confirmed").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO orders")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsOrderSnapshotAggregate(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "45454545-4545-4545-4545-454545454545", EventType: "order-service.orders.changed", SchemaVersion: 1, AggregateType: "orders", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "order-service", Payload: json.RawMessage(`{"order_id":"22222222-2222-2222-2222-222222222222","gig_id":"77777777-7777-7777-7777-777777777777","package_id":"88888888-8888-8888-8888-888888888888","gig_title":"Snapshot gig","package_tier":"basic","package_description":"description","package_delivery_days":3,"price_cents":1200,"currency":"USD"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO order_gig_snapshot")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsOrderChildAggregatesThroughOrderRepository(t *testing.T) {
	cases := []struct {
		name, payload, query string
	}{
		{"requirements", `{"order_id":"order-1","question_id":"question-1","answer_value":"answer"}`, "INSERT INTO order_requirement_answers"},
		{"message", `{"order_id":"order-1","message":"hello"}`, "INSERT INTO order_buyer_messages"},
		{"delivery", `{"order_id":"order-1","seller_id":"seller-1","delivery_message":"done"}`, "INSERT INTO order_deliveries"},
		{"delivery file", `{"order_id":"order-1","file_id":"file-1","sort_order":2}`, "INSERT INTO order_delivery_files"},
		{"attachment", `{"order_id":"order-1","attachment_id":"attachment-1","file_id":"file-1","sort_order":1}`, "INSERT INTO order_attachments"},
		{"revision", `{"order_id":"order-1","buyer_id":"buyer-1","reason":"needs changes"}`, "INSERT INTO order_revision_requests"},
		{"dispute", `{"order_id":"order-1","buyer_id":"buyer-1","reason":"late","initiator_user_id":"buyer-1","initiator_role":"buyer","dispute_type":"buyer_dispute_after_delivery"}`, "INSERT INTO order_disputes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, mock, closeDB := testConsumer(t)
			defer closeDB()
			event := events.Envelope{EventID: "child-" + tc.name, EventType: "order-service.orders.changed", AggregateType: "orders", AggregateID: "order-1", SourceService: "order-service", Payload: json.RawMessage(tc.payload)}
			raw, _ := json.Marshal(event)
			expectClaim(mock, 1)
			mock.ExpectExec(regexp.QuoteMeta(tc.query)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			if err := c.process(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConsumerProjectsPostgresOutboxOrderRevisionPayload(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{
		EventID:       "8ed1d216-c864-3271-fdf6-4236f5b059e6",
		EventType:     "order-service.orders.changed",
		SchemaVersion: 1,
		AggregateType: "orders",
		AggregateID:   "3385497",
		SourceService: "order-service",
		OccurredAt:    time.Date(2026, time.September, 26, 15, 40, 15, 925682000, time.UTC),
		Payload:       json.RawMessage(`{"order_id":"3385497","buyer_id":"3376406","reason":"k6 revision request","created_at":"2026-09-26T15:40:15.921458+00:00"}`),
	}
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	expectClaim(mock, 1)
	expectation := mock.ExpectExec(regexp.QuoteMeta("INSERT INTO order_revision_requests"))
	expectation.WithArgs("3385497", "3376406", "k6 revision request", sqlmock.AnyArg()).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerDeletesDeactivatedGigPackage(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "46464646-4646-4646-4646-464646464646", EventType: "gig-service.gig_packages.changed", Operation: "deactivated", AggregateType: "gig_packages", AggregateID: "88888888-8888-8888-8888-888888888888", SourceService: "gig-service", Payload: json.RawMessage(`{"package_id":"88888888-8888-8888-8888-888888888888"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM packages")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerDeletesDeactivatedFile(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "47474747-4747-4747-4747-474747474747", EventType: "file-service.files.changed", Operation: "deactivated", AggregateType: "file", AggregateID: "99999999-9999-9999-9999-999999999999", SourceService: "file-service", Payload: json.RawMessage(`{"file_id":"99999999-9999-9999-9999-999999999999"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("DELETE FROM files")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsPaymentIntent(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "55555555-5555-5555-5555-555555555555", EventType: "payment-service.payment_intents.changed", SchemaVersion: 1, AggregateType: "payment_intents", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "payment-service", Payload: json.RawMessage(`{"payment_intent_id":"22222222-2222-2222-2222-222222222222","order_id":"33333333-3333-3333-3333-333333333333","provider":"stripe","amount_cents":100,"currency":"usd","status":"pending"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO payment_intents")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsPaymentWebhookEvent(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "abababab-abab-abab-abab-abababababab", EventType: "payment-service.payment_webhook_events.changed", SchemaVersion: 1, AggregateType: "payment_webhook_events", AggregateID: "abababab-abab-abab-abab-abababababab", SourceService: "payment-service", Payload: json.RawMessage(`{"event_id":"abababab-abab-abab-abab-abababababab","provider":"stripe","order_id":"33333333-3333-3333-3333-333333333333","payment_intent_id":"22222222-2222-2222-2222-222222222222","status":"succeeded","payload_json":"{}"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO payment_webhook_events")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsPaymentRelease(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "cdcdcdcd-cdcd-cdcd-cdcd-cdcdcdcdcdcd", EventType: "payment-service.payment_releases.changed", SchemaVersion: 1, AggregateType: "payment_releases", AggregateID: "cdcdcdcd-cdcd-cdcd-cdcd-cdcdcdcdcdcd", SourceService: "payment-service", Payload: json.RawMessage(`{"payment_release_id":"cdcdcdcd-cdcd-cdcd-cdcd-cdcdcdcdcdcd","order_id":"33333333-3333-3333-3333-333333333333","payment_intent_id":"22222222-2222-2222-2222-222222222222","seller_user_id":"44444444-4444-4444-4444-444444444444","amount_cents":100,"currency":"usd","freelancer_percentage":70,"customer_percentage":30,"freelancer_amount_cents":70,"customer_amount_cents":30,"stripe_refund_id":"re_1","idempotency_key":"release-1","status":"pending"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO payment_releases")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerPreservesIncompleteCanonicalRowsInFallbackStore(t *testing.T) {
	cases := []struct {
		name, eventType, aggregateType, payload string
	}{
		{name: "gig", eventType: "gig-service.gigs.changed", aggregateType: "gigs", payload: `{"gig_id":"gig-1","status":"published"}`},
		{name: "payment intent", eventType: "payment-service.payment_intents.changed", aggregateType: "payment_intents", payload: `{"payment_intent_id":"pi-1"}`},
		{name: "review", eventType: "review-service.reviews.changed", aggregateType: "reviews", payload: `{"review_id":"review-1"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, mock, closeDB := testConsumer(t)
			defer closeDB()
			event := events.Envelope{EventID: "fallback-" + tc.name, EventType: tc.eventType, SchemaVersion: 1, AggregateType: tc.aggregateType, AggregateID: "aggregate-1", SourceService: "fixture", Payload: json.RawMessage(tc.payload)}
			raw, _ := json.Marshal(event)
			expectClaim(mock, 1)
			mock.ExpectExec(regexp.QuoteMeta("INSERT INTO migration_event_payloads")).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			if err := c.process(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestConsumerProjectsConnectAccount(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "12121212-1212-1212-1212-121212121212", EventType: "payment-service.connect_accounts.changed", SchemaVersion: 1, AggregateType: "connect_accounts", AggregateID: "34343434-3434-3434-3434-343434343434", SourceService: "payment-service", Payload: json.RawMessage(`{"user_id":"34343434-3434-3434-3434-343434343434","stripe_account_id":"acct_fixture","status":"pending"}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO connect_accounts")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsReview(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "66666666-6666-6666-6666-666666666666", EventType: "review-service.reviews.changed", SchemaVersion: 1, AggregateType: "reviews", AggregateID: "22222222-2222-2222-2222-222222222222", SourceService: "review-service", Payload: json.RawMessage(`{"review_id":"22222222-2222-2222-2222-222222222222","order_id":"33333333-3333-3333-3333-333333333333","gig_id":"44444444-4444-4444-4444-444444444444","buyer_id":"55555555-5555-5555-5555-555555555555","buyer_username":"buyer","seller_id":"66666666-6666-6666-6666-666666666666","seller_username":"seller","content":"ok","rating":5}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO reviews")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsGigAggregate(t *testing.T) {
	c, mock, closeDB := testConsumer(t)
	defer closeDB()
	event := events.Envelope{EventID: "99999999-9999-9999-9999-999999999999", EventType: "gig-service.gigs.changed", SchemaVersion: 1, AggregateType: "gigs", AggregateID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", SourceService: "gig-service", Payload: json.RawMessage(`{"gig_id":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","freelancer_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","seller_username":"seller","slug":"fixture-gig","status":"draft","title":"Fixture gig","currency":"USD","category_id":1}`)}
	raw, _ := json.Marshal(event)
	expectClaim(mock, 1)
	expectUnmappedProjectionIdentity(mock, "gig", "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", 101)
	expectUnmappedProjectionIdentity(mock, "user", "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", 202)
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO services")).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectCommit()
	if err := c.process(context.Background(), raw); err != nil {
		t.Fatal(err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatal(err)
	}
}

func TestConsumerProjectsGigChildAggregates(t *testing.T) {
	cases := []struct {
		name, eventType, aggregateType, aggregateID string
		payload                                     string
	}{
		{"package", "gig-service.gig_packages.changed", "gig_packages", "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", `{"package_id":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa","gig_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","tier":"basic","description":"starter","delivery_days":2,"price_cents":100}`},
		{"question", "gig-service.gig_questions.changed", "gig_questions", "cccccccc-cccc-cccc-cccc-cccccccccccc", `{"question_id":"cccccccc-cccc-cccc-cccc-cccccccccccc","gig_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","content":"Need a logo","sort_order":0}`},
		{"media", "gig-service.gig_media.changed", "gig_media", "dddddddd-dddd-dddd-dddd-dddddddddddd", `{"media_id":"dddddddd-dddd-dddd-dddd-dddddddddddd","gig_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","file_id":"eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee","sort_order":0}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, mock, closeDB := testConsumer(t)
			defer closeDB()
			event := events.Envelope{EventID: tc.aggregateID, EventType: tc.eventType, SchemaVersion: 1, AggregateType: tc.aggregateType, AggregateID: tc.aggregateID, SourceService: "gig-service", Payload: json.RawMessage(tc.payload)}
			raw, _ := json.Marshal(event)
			expectClaim(mock, 1)
			mock.ExpectExec(regexp.QuoteMeta("INSERT INTO " + map[string]string{"gig_packages": "packages", "gig_questions": "service_questions", "gig_media": "services_files"}[tc.aggregateType])).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectCommit()
			if err := c.process(context.Background(), raw); err != nil {
				t.Fatal(err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEventIdentityIDUsesChildPayloadIdentity(t *testing.T) {
	event := events.Envelope{
		AggregateType: "gig_packages",
		AggregateID:   "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa",
		Payload:       json.RawMessage(`{"package_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","gig_id":"aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa"}`),
	}
	if got := eventIdentityID(event); got != "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb" {
		t.Fatalf("eventIdentityID() = %q, want package UUID", got)
	}
}
