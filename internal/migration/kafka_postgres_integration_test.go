//go:build integration

package migration

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	"github.com/segmentio/kafka-go"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go"
	tckafka "github.com/testcontainers/testcontainers-go/modules/kafka"
	"github.com/testcontainers/testcontainers-go/wait"
	"ofm_backend/internal/persistence"
)

func TestKafkaProjectionWritesPostgresAndIsIdempotent(t *testing.T) {
	testcontainers.SkipIfProviderIsNotHealthy(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pg := startProjectionPostgres(t, ctx)
	defer testcontainers.TerminateContainer(pg)
	db := connectProjectionPostgres(t, ctx, pg)
	defer db.Close()
	applyProjectionMigrations(t, db)

	kc, err := tckafka.Run(ctx, "confluentinc/confluent-local:7.5.0", tckafka.WithClusterID("monolith-projection-test"))
	require.NoError(t, err)
	defer testcontainers.TerminateContainer(kc)
	brokers, err := kc.Brokers(ctx)
	require.NoError(t, err)
	topic := "migration.user.profile.updated"
	authTopics := []string{"migration.auth.email_verification_codes.changed", "migration.auth.refresh_tokens.changed"}
	admin, err := kafka.Dial("tcp", brokers[0])
	require.NoError(t, err)
	require.NoError(t, admin.CreateTopics(kafka.TopicConfig{Topic: topic, NumPartitions: 1, ReplicationFactor: 1}))
	for _, authTopic := range authTopics {
		require.NoError(t, admin.CreateTopics(kafka.TopicConfig{Topic: authTopic, NumPartitions: 1, ReplicationFactor: 1}))
	}
	require.NoError(t, admin.Close())

	consumer, err := NewConsumer(persistence.New(db), brokers[0], strings.Join(append([]string{topic}, authTopics...), ","), "monolith-projection-e2e")
	require.NoError(t, err)
	consumeCtx, stopConsumer := context.WithCancel(ctx)
	defer stopConsumer()
	go func() { _ = consumer.Subscribe(consumeCtx) }()

	event := events.Envelope{
		EventID: "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa", EventType: "user.profile.updated",
		SchemaVersion: 1, AggregateType: "user", AggregateID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb",
		SourceService: "user-service", AggregateVersion: 1,
		Payload: json.RawMessage(`{"user_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","username":"projection-user","email":"projection@example.test"}`),
	}
	raw, err := json.Marshal(event)
	require.NoError(t, err)
	writer := &kafka.Writer{Addr: kafka.TCP(brokers[0]), Topic: topic, Balancer: &kafka.Hash{}}
	defer writer.Close()
	require.NoError(t, writer.WriteMessages(ctx, kafka.Message{Key: []byte(event.AggregateID), Value: raw}))
	require.Eventually(t, func() bool {
		var username string
		return db.GetContext(ctx, &username, `SELECT username FROM users WHERE user_id=$1`, event.AggregateID) == nil && username == "projection-user"
	}, 20*time.Second, 200*time.Millisecond)

	// The same event must not apply a second projection or create a duplicate.
	require.NoError(t, writer.WriteMessages(ctx, kafka.Message{Key: []byte(event.AggregateID), Value: raw}))
	time.Sleep(500 * time.Millisecond)
	var processed, users int
	require.NoError(t, db.GetContext(ctx, &processed, `SELECT COUNT(*) FROM processed_events WHERE event_id=$1`, event.EventID))
	require.NoError(t, db.GetContext(ctx, &users, `SELECT COUNT(*) FROM users WHERE user_id=$1`, event.AggregateID))
	require.Equal(t, 1, processed)
	require.Equal(t, 1, users)

	deactivated := events.Envelope{
		EventID: "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb", EventType: events.UserProfileDeactivated,
		Operation: "deactivated", SchemaVersion: 1, AggregateType: "user", AggregateID: event.AggregateID,
		SourceService: "user-service", AggregateVersion: 2,
		Payload: json.RawMessage(`{"user_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb"}`),
	}
	deactivatedRaw, err := json.Marshal(deactivated)
	require.NoError(t, err)
	require.NoError(t, writer.WriteMessages(ctx, kafka.Message{Key: []byte(event.AggregateID), Value: deactivatedRaw}))
	require.Eventually(t, func() bool {
		var active bool
		var status string
		return db.QueryRowContext(ctx, `SELECT is_active,status FROM users WHERE user_id=$1`, event.AggregateID).Scan(&active, &status) == nil && !active && status == "deactivated"
	}, 20*time.Second, 200*time.Millisecond)

	// Replaying the same deactivation must remain idempotent.
	require.NoError(t, writer.WriteMessages(ctx, kafka.Message{Key: []byte(event.AggregateID), Value: deactivatedRaw}))
	time.Sleep(500 * time.Millisecond)
	var deactivatedProcessed int
	require.NoError(t, db.GetContext(ctx, &deactivatedProcessed, `SELECT COUNT(*) FROM processed_events WHERE event_id=$1`, deactivated.EventID))
	require.Equal(t, 1, deactivatedProcessed)

	verification := events.Envelope{EventID: "cccccccc-cccc-cccc-cccc-cccccccccccc", EventType: "auth-service.email_verification_codes.changed", AggregateType: "auth", AggregateID: "dddddddd-dddd-dddd-dddd-dddddddddddd", SourceService: "auth-service", Payload: json.RawMessage(`{"email_verification_code_id":"dddddddd-dddd-dddd-dddd-dddddddddddd","user_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","token_hash":"verification-hash","expires_at":"2026-08-08T22:00:00Z"}`)}
	verificationRaw, err := json.Marshal(verification)
	require.NoError(t, err)
	verificationWriter := &kafka.Writer{Addr: kafka.TCP(brokers[0]), Topic: authTopics[0], Balancer: &kafka.Hash{}}
	defer verificationWriter.Close()
	require.NoError(t, verificationWriter.WriteMessages(ctx, kafka.Message{Key: []byte(verification.AggregateID), Value: verificationRaw}))
	require.Eventually(t, func() bool {
		var tokenHash string
		return db.GetContext(ctx, &tokenHash, `SELECT token_hash FROM email_verification_codes WHERE email_verification_code_id=$1`, verification.AggregateID) == nil && tokenHash == "verification-hash"
	}, 20*time.Second, 200*time.Millisecond)

	refresh := events.Envelope{EventID: "eeeeeeee-eeee-eeee-eeee-eeeeeeeeeeee", EventType: "auth-service.refresh_tokens.changed", AggregateType: "auth", AggregateID: "ffffffff-ffff-ffff-ffff-ffffffffffff", SourceService: "auth-service", Payload: json.RawMessage(`{"refresh_token_id":"ffffffff-ffff-ffff-ffff-ffffffffffff","user_id":"bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb","token_hash":"refresh-hash","expires_at":"2026-08-08T22:00:00Z"}`)}
	refreshRaw, err := json.Marshal(refresh)
	require.NoError(t, err)
	refreshWriter := &kafka.Writer{Addr: kafka.TCP(brokers[0]), Topic: authTopics[1], Balancer: &kafka.Hash{}}
	defer refreshWriter.Close()
	require.NoError(t, refreshWriter.WriteMessages(ctx, kafka.Message{Key: []byte(refresh.AggregateID), Value: refreshRaw}))
	require.Eventually(t, func() bool {
		var tokenHash string
		return db.GetContext(ctx, &tokenHash, `SELECT token_hash FROM refresh_tokens WHERE refresh_token_id=$1`, refresh.AggregateID) == nil && tokenHash == "refresh-hash"
	}, 20*time.Second, 200*time.Millisecond)
}

func startProjectionPostgres(t *testing.T, ctx context.Context) testcontainers.Container {
	t.Helper()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: testcontainers.ContainerRequest{
		Image: "postgres:16-alpine", ExposedPorts: []string{"5432/tcp"},
		Env:        map[string]string{"POSTGRES_USER": "test", "POSTGRES_PASSWORD": "test", "POSTGRES_DB": "test"},
		WaitingFor: wait.ForListeningPort("5432/tcp"),
	}, Started: true})
	require.NoError(t, err)
	return container
}

func connectProjectionPostgres(t *testing.T, ctx context.Context, container testcontainers.Container) *sqlx.DB {
	t.Helper()
	host, err := container.Host(ctx)
	require.NoError(t, err)
	port, err := container.MappedPort(ctx, "5432/tcp")
	require.NoError(t, err)
	db, err := sqlx.ConnectContext(ctx, "pgx", fmt.Sprintf("postgres://test:test@%s:%s/test?sslmode=disable", host, port.Port()))
	require.NoError(t, err)
	return db
}

func applyProjectionMigrations(t *testing.T, db *sqlx.DB) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join("..", "..", "migration", "postgres"))
	require.NoError(t, err)
	paths := make([]string, 0, len(entries))
	for _, entry := range entries {
		if len(entry.Name()) >= 7 && filepath.Ext(entry.Name()) == ".sql" && entry.Name()[len(entry.Name())-7:] == ".up.sql" {
			paths = append(paths, filepath.Join("..", "..", "migration", "postgres", entry.Name()))
		}
	}
	sort.Strings(paths)
	for _, path := range paths {
		contents, err := os.ReadFile(path)
		require.NoError(t, err)
		_, err = db.Exec(string(contents))
		require.NoError(t, err, path)
	}
}
