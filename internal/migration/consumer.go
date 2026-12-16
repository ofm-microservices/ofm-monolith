// Package migration contains the monolith-side migration event projection.
package migration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	"github.com/ofm-microservices/ofm-common/pkg/migration/events"
	kafkaprop "github.com/ofm-microservices/ofm-common/pkg/observability/kafka"
	requestmetadata "github.com/ofm-microservices/ofm-common/pkg/observability/metadata"
	sharedtracing "github.com/ofm-microservices/ofm-common/pkg/observability/tracing"
	"github.com/ofm-microservices/ofm-common/pkg/resilience"
	"github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"ofm_backend/internal/observability"
	"ofm_backend/internal/persistence"
)

// Consumer applies canonical migration events to the legacy database.
type Consumer struct {
	db                               *persistence.Store
	brokers, topics, group, dlqTopic string
	projector                        Projector
	readers                          []*kafka.Reader
	readersMu                        sync.Mutex
	attempts                         map[string]int
	attemptsMu                       sync.Mutex
	obs                              *observability.Runtime
	identityMapping                  bool
	mappingOnly                      bool
}

// SetMappingOnly disables business-table projection while retaining canonical
// event consumption for UUID identity mappings and fallback operation status.
func (c *Consumer) SetMappingOnly(enabled bool) { c.mappingOnly = enabled }

// SetObservability attaches structured logging, tracing and metrics to the consumer.
func (c *Consumer) SetObservability(obs *observability.Runtime) { c.obs = obs }

// NewConsumer constructs a monolith projection consumer.
func NewConsumer(store *persistence.Store, brokers, topics, group string) (*Consumer, error) {
	if store == nil {
		return nil, fmt.Errorf("migration consumer database is nil")
	}
	if strings.TrimSpace(brokers) == "" || strings.TrimSpace(topics) == "" || strings.TrimSpace(group) == "" {
		return nil, fmt.Errorf("migration Kafka consumer configuration is incomplete")
	}
	return &Consumer{db: store, brokers: brokers, topics: topics, group: group, projector: NewProjector(), attempts: make(map[string]int), identityMapping: os.Getenv("MIGRATION_ID_MAPPING_ENABLED") != "false"}, nil
}

// SetDLQTopic configures the operational dead-letter topic. The monolith
// remains consumer-only for business events; DLQ publication is failure
// handling for events it could not project.
func (c *Consumer) SetDLQTopic(topic string) { c.dlqTopic = strings.TrimSpace(topic) }

// Close releases the Kafka readers owned by the projection consumer.
func (c *Consumer) Close() {
	c.readersMu.Lock()
	readers := append([]*kafka.Reader(nil), c.readers...)
	c.readersMu.Unlock()
	for _, reader := range readers {
		_ = reader.Close()
	}
}

// Subscribe starts Kafka consumers. The monolith only reads and commits source
// topics; it never publishes Kafka messages.
func (c *Consumer) Subscribe(ctx context.Context) error {
	brokers := splitBrokers(c.brokers)
	if len(brokers) == 0 {
		return fmt.Errorf("migration Kafka broker list is empty")
	}
	configuredTopics := 0
	for _, topic := range strings.Split(c.topics, ",") {
		topic = strings.TrimSpace(topic)
		if topic == "" {
			continue
		}
		configuredTopics++
		// kafka-go's consumer-group reader automatically receives assignments
		// for all partitions of a topic. Creating one reader per partition makes
		// every replica join the same group hundreds of times, which causes
		// coordinator churn and prevents stable offset commits.
		group := c.group + "-" + strings.ReplaceAll(topic, ".", "-")
		reader := kafka.NewReader(kafkaprop.ConsumerReaderConfig(kafka.ReaderConfig{
			Brokers:  brokers,
			Topic:    topic,
			GroupID:  group,
			MinBytes: 1,
			MaxBytes: 10 << 20,
			MaxWait:  50 * time.Millisecond,
		}))
		c.readersMu.Lock()
		c.readers = append(c.readers, reader)
		c.readersMu.Unlock()
		go c.consume(ctx, reader)
	}
	go c.retryPending(ctx)
	if configuredTopics == 0 {
		return fmt.Errorf("migration Kafka topic list is empty")
	}
	<-ctx.Done()
	return nil
}

// retryPending replays dependency-blocked events independently from Kafka
// partitions, so one out-of-order event cannot hold unrelated traffic hostage.
func (c *Consumer) retryPending(ctx context.Context) {
	policy := resilience.RetryPolicyFromEnv()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rows, err := c.db.ListDuePendingProjections(ctx, 100)
			if err != nil {
				continue
			}
			for _, row := range rows {
				event := events.Envelope{EventID: row.EventID, CommandID: row.CommandID, CorrelationID: row.CorrelationID, CausationID: row.CausationID, IdempotencyKey: row.IdempotencyKey, EventType: row.EventType, Operation: row.Operation, SchemaVersion: row.SchemaVersion, SourceService: row.SourceService, AggregateType: row.AggregateType, AggregateID: row.AggregateID, AggregateVersion: row.AggregateVersion, OccurredAt: row.OccurredAt, Payload: row.Payload}
				err = c.process(ctx, mustMarshalEvent(event))
				if err == nil || isDeferred(err) {
					if isDeferred(err) {
						_ = c.db.ReschedulePendingProjection(ctx, row.EventID, row.Attempts+1, time.Now().UTC().Add(time.Duration(row.Attempts+1)*time.Second), err.Error())
					} else {
						_ = c.db.DeletePendingProjection(ctx, row.EventID)
					}
					continue
				}
				attempts := row.Attempts + 1
				if attempts >= policy.MaxAttempts {
					hash := sha256.Sum256([]byte(row.EventID))
					var offset int64
					for _, b := range hash[:8] {
						offset = (offset << 8) | int64(b)
					}
					_ = c.db.RecordMigrationFailure(ctx, persistence.MigrationFailure{OriginalTopic: "pending-projection", OriginalOffset: offset, OriginalKey: []byte(row.EventID), OriginalValue: row.Payload, Attempts: attempts, ErrorClass: "pending_projection", ErrorMessage: err.Error(), FailedAt: time.Now().UTC()})
					_ = c.db.DeletePendingProjection(ctx, row.EventID)
				} else {
					_ = c.db.ReschedulePendingProjection(ctx, row.EventID, attempts, time.Now().UTC().Add(resilience.BackoffDelay(policy, attempts)), err.Error())
				}
			}
		}
	}
}

func mustMarshalEvent(event events.Envelope) []byte {
	data, _ := json.Marshal(event)
	return data
}

func splitBrokers(configured string) []string {
	brokers := make([]string, 0)
	for _, broker := range strings.Split(configured, ",") {
		if broker = strings.TrimSpace(broker); broker != "" {
			brokers = append(brokers, broker)
		}
	}
	return brokers
}

func (c *Consumer) consume(ctx context.Context, reader *kafka.Reader) {
	for {
		messages := make([]kafka.Message, 0, 32)
		first, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if c.obs != nil {
				c.obs.Logger.Error("migration Kafka fetch failed; retrying", logging.String("topic", reader.Config().Topic), logging.Err(err))
			}
			timer := time.NewTimer(time.Second)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					<-timer.C
				}
				return
			case <-timer.C:
			}
			continue
		}
		messages = append(messages, first)
		for len(messages) < 32 {
			fetchCtx, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
			message, fetchErr := reader.FetchMessage(fetchCtx)
			cancel()
			if fetchErr != nil {
				break
			}
			messages = append(messages, message)
		}
		results := make(chan error, len(messages))
		work := make(chan kafka.Message)
		workers := 8
		if len(messages) < workers {
			workers = len(messages)
		}
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for message := range work {
					results <- c.processMessage(ctx, message)
				}
			}()
		}
		for _, message := range messages {
			work <- message
		}
		close(work)
		wg.Wait()
		close(results)
		for processErr := range results {
			if processErr != nil {
				return
			}
		}
		if err := reader.CommitMessages(ctx, messages...); err != nil {
			if c.obs != nil {
				c.obs.Logger.Error("migration Kafka batch commit failed", logging.String("topic", reader.Config().Topic), logging.Int("messages", len(messages)), logging.Err(err))
			}
			return
		}
	}
}

func (c *Consumer) processMessage(ctx context.Context, message kafka.Message) error {
	// Registration code/completion topics carry client notifications, not the
	// migration envelope consumed by the legacy projection. They share the
	// migration prefix for routing compatibility, so acknowledge plain
	// notifications instead of retrying them forever and blocking the batch.
	if strings.HasPrefix(message.Topic, "migration.registration.") &&
		message.Topic != "migration.registration-saga-service.registration.changed" {
		// These topics are registration-service client notifications, not legacy
		// projection events. Acknowledge both the current notification shape and
		// older malformed envelopes; retrying them can permanently block a Kafka
		// partition before the actual CDC projection event is reached.
		return nil
	}
	key := fmt.Sprintf("%s/%d/%d", message.Topic, message.Partition, message.Offset)
	messageCtx := ctx
	if c.obs != nil {
		messageCtx = otelKafkaExtract(ctx, message.Headers)
		c.obs.Meter.IncKafkaReceived(message.Topic)
	}
	started := time.Now()
	retryPolicy := resilience.RetryPolicyFromEnv()
	for {
		var span trace.Span
		if c.obs != nil {
			messageCtx, span = c.obs.Tracer.Start(messageCtx, "kafka.project "+message.Topic, trace.WithSpanKind(trace.SpanKindConsumer))
		}
		err := c.process(messageCtx, message.Value)
		if span != nil {
			if err != nil {
				span.RecordError(err)
			}
			span.End()
		}
		if err == nil || isDeferred(err) {
			c.clearAttempt(key)
			if c.obs != nil {
				c.obs.Meter.ObserveKafkaProcessed(message.Topic, "success", time.Since(started))
			}
			return nil
		}
		attempt := c.incrementAttempt(key)
		if attempt >= retryPolicy.MaxAttempts {
			failure := persistence.MigrationFailure{OriginalTopic: message.Topic, OriginalPartition: message.Partition, OriginalOffset: message.Offset, OriginalKey: message.Key, OriginalValue: message.Value, Attempts: attempt, ErrorClass: "projection", ErrorMessage: err.Error(), FailedAt: time.Now().UTC()}
			recordCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			recordErr := c.db.RecordMigrationFailure(recordCtx, failure)
			cancel()
			if recordErr == nil {
				c.clearAttempt(key)
				return nil
			}
		}
		if c.obs != nil {
			c.obs.Meter.IncKafkaRetry(message.Topic)
			c.obs.Meter.IncKafkaError(message.Topic)
			fields := []logging.Field{logging.String("topic", message.Topic), logging.Int("partition", message.Partition), logging.String("offset", strconv.FormatInt(message.Offset, 10)), logging.Attempt(attempt), logging.Err(err)}
			fields = append(fields, sharedtracing.Fields(messageCtx)...)
			c.obs.Logger.Error("migration projection retry", fields...)
		}
		backoff := resilience.BackoffDelay(retryPolicy, attempt)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			c.clearAttempt(key)
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func isDeferred(err error) bool {
	_, ok := err.(*DeferredProjectionError)
	return ok
}

type kafkaCarrier struct{ headers []kafka.Header }

func (c kafkaCarrier) Get(key string) string {
	for _, h := range c.headers {
		if strings.EqualFold(h.Key, key) {
			return string(h.Value)
		}
	}
	return ""
}
func (kafkaCarrier) Set(string, string) {}
func (kafkaCarrier) Keys() []string {
	return []string{"traceparent", "tracestate", "baggage", "x-request-id", "x-correlation-id", "idempotency-key", "x-test-run-id", "x-test-scenario"}
}
func otelKafkaExtract(ctx context.Context, headers []kafka.Header) context.Context {
	carrier := kafkaCarrier{headers: headers}
	ctx = otel.GetTextMapPropagator().Extract(ctx, carrier)
	return requestmetadata.WithValues(ctx, requestmetadata.Values{
		RequestID: carrier.Get("x-request-id"), CorrelationID: carrier.Get("x-correlation-id"),
		IdempotencyKey: carrier.Get("idempotency-key"), TestRunID: carrier.Get("x-test-run-id"),
		TestScenarioID: carrier.Get("x-test-scenario"),
	})
}

func (c *Consumer) incrementAttempt(key string) int {
	c.attemptsMu.Lock()
	defer c.attemptsMu.Unlock()
	c.attempts[key]++
	return c.attempts[key]
}
func (c *Consumer) clearAttempt(key string) {
	c.attemptsMu.Lock()
	defer c.attemptsMu.Unlock()
	delete(c.attempts, key)
}

func (c *Consumer) process(ctx context.Context, raw []byte) error {
	var event events.Envelope
	if err := json.Unmarshal(raw, &event); err != nil {
		return fmt.Errorf("decode migration event: %w", err)
	}
	if event.EventID == "" || event.EventType == "" || (event.AggregateID == "" && event.EventType != "migration.recovery.completed") {
		return fmt.Errorf("migration event is missing required metadata")
	}
	tx, err := c.db.BeginTxx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin projection transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	claimed, err := persistence.NewMigrationRepository(tx).ClaimEvent(ctx, event.EventID, event.EventType, event.SourceService, event.AggregateType, event.AggregateID, event.AggregateVersion)
	if err != nil {
		return fmt.Errorf("claim migration event: %w", err)
	}
	if !claimed {
		return tx.Commit()
	}
	// Recovery completion is an acknowledgement for a monolith fallback
	// operation, not a normal business projection. It must close the exact
	// outbox row in both full CDC mode and mapping-only mode; otherwise the
	// Kafka event is consumed successfully while the fallback remains pending.
	if event.EventType == "migration.recovery.completed" {
		if err := c.bindFallbackMapping(ctx, tx, event); err != nil {
			return fmt.Errorf("bind recovery completion: %w", err)
		}
		return tx.Commit()
	}
	// Recovery completion events carry the command correlation and the UUID
	// returned by the normal microservice flow. Bind that UUID to the reserved
	// numeric identity before any generic canonical mapping can allocate a new
	// sequence value.
	if c.mappingOnly {
		if err := c.bindFallbackMapping(ctx, tx, event); err != nil {
			return fmt.Errorf("bind fallback mapping: %w", err)
		}
		if event.EventType == "order-service.orders.changed" {
			if err := projectRecoveryOrderContext(ctx, tx, event); err != nil {
				return fmt.Errorf("project recovery order context: %w", err)
			}
		}
		// Chat is a recovery dependency rather than a general read projection:
		// message fallback needs the order-scoped participant context, while the
		// other bounded contexts remain mapping-only.
		if event.EventType == "chat-service.chat.changed" {
			if err := projectChatNumeric(tx, event); err != nil {
				if isDependencyFailure(err) {
					// This mapping-only branch has its own narrow projector, so it
					// must apply the same dependency parking contract as the
					// generic projector instead of sending an out-of-order chat
					// event to the permanent projection-failure table.
					projectionErr := err
					_ = tx.Rollback()
					pendingTx, beginErr := c.db.BeginTxx(ctx, nil)
					if beginErr != nil {
						return fmt.Errorf("begin deferred chat projection: %w", beginErr)
					}
					pendingRepo := persistence.NewMigrationRepository(pendingTx)
					if releaseErr := pendingRepo.ReleaseEventClaim(ctx, event.EventID); releaseErr != nil {
						_ = pendingTx.Rollback()
						return fmt.Errorf("release deferred chat claim: %w", releaseErr)
					}
					pending := persistence.PendingProjection{Event: event, MissingDependency: "foreign_key", Attempts: 0, NextAttemptAt: time.Now().UTC(), LastError: projectionErr.Error()}
					if pendingErr := pendingRepo.StorePendingProjection(ctx, pending); pendingErr != nil {
						_ = pendingTx.Rollback()
						return fmt.Errorf("store deferred chat projection: %w", pendingErr)
					}
					if commitErr := pendingTx.Commit(); commitErr != nil {
						return fmt.Errorf("commit deferred chat projection: %w", commitErr)
					}
					return &DeferredProjectionError{EventID: event.EventID}
				}
				return fmt.Errorf("project chat recovery context: %w", err)
			}
		}
		// Mapping-only mode still records every canonical UUID. The fallback
		// binder may have claimed a reserved identity; this idempotent call is
		// therefore deliberately second and only fills the ordinary CDC case.
		identityID := eventIdentityID(event)
		if _, parseErr := uuid.Parse(identityID); parseErr == nil {
			resolver, resolverErr := persistence.NewProjectionIdentityResolver(tx)
			if resolverErr != nil {
				return resolverErr
			}
			if _, resolverErr = resolver.EnsureCanonicalIdentity(ctx, entityType(event.AggregateType, ""), identityID); resolverErr != nil {
				return fmt.Errorf("record mapping-only identity: %w", resolverErr)
			}
		}
		return tx.Commit()
	}
	// Keep the canonical UUID event intact for dependency retries. Resolve the
	// aggregate and every UUID reference in one sorted pass before any projector
	// writes recovery context. Resolving the aggregate separately first can
	// invert advisory-lock order against another event resolving related IDs.
	canonicalEvent := event
	if c.identityMapping {
		normalized, normalizeErr := normalizeProjectionIDs(ctx, tx, event)
		if normalizeErr != nil {
			return fmt.Errorf("normalize projection IDs: %w", normalizeErr)
		}
		event = normalized
	}
	if event.AggregateVersion > 0 {
		var latest int64
		err := tx.GetContext(ctx, &latest, `
			SELECT COALESCE(MAX(aggregate_version), 0)
			FROM processed_events
			WHERE aggregate_type = $1 AND aggregate_id = $2 AND event_id <> $3
		`, event.AggregateType, event.AggregateID, event.EventID)
		if err != nil {
			return fmt.Errorf("read aggregate projection version: %w", err)
		}
		if latest > 0 && event.AggregateVersion <= latest {
			// A duplicate or stale CDC version is already represented by the
			// projection journal. Keep the idempotency claim and do not replay
			// an older row against a newer numeric projection.
			return tx.Commit()
		}
		if latest > 0 && event.AggregateVersion != latest+1 {
			return fmt.Errorf("aggregate version out of order: got %d after %d", event.AggregateVersion, latest)
		}
	}
	// Recovery chat writes need order participants and gig/package context in
	// every projection mode. Mapping-only mode has a dedicated branch above;
	// full projection mode must persist the same recovery context as well.
	if event.EventType == "order-service.orders.changed" {
		if err := projectRecoveryOrderContext(ctx, tx, event); err != nil {
			return fmt.Errorf("project recovery order context: %w", err)
		}
	}
	projector := c.projector
	if projector == nil {
		projector = NewProjector()
	}
	if err := projector.Project(tx, event); err != nil {
		if isDependencyFailure(err) {
			projectionErr := err
			// The projection transaction is aborted by the FK violation. Roll it
			// back first, then durably release the claim and park the event in a
			// fresh transaction for dependency-aware replay.
			_ = tx.Rollback()
			pendingTx, beginErr := c.db.BeginTxx(ctx, nil)
			if beginErr != nil {
				return fmt.Errorf("begin deferred projection transaction: projection=%v; begin=%w", projectionErr, beginErr)
			}
			pendingRepo := persistence.NewMigrationRepository(pendingTx)
			if deleteErr := pendingRepo.ReleaseEventClaim(ctx, event.EventID); deleteErr != nil {
				_ = pendingTx.Rollback()
				return fmt.Errorf("release dependency-blocked event claim: projection=%v; release=%w", projectionErr, deleteErr)
			}
			pending := persistence.PendingProjection{Event: canonicalEvent, MissingDependency: "foreign_key", Attempts: 0, NextAttemptAt: time.Now().UTC(), LastError: err.Error()}
			if pendingErr := pendingRepo.StorePendingProjection(ctx, pending); pendingErr != nil {
				_ = pendingTx.Rollback()
				return fmt.Errorf("store dependency-blocked projection: %w", pendingErr)
			}
			if commitErr := pendingTx.Commit(); commitErr != nil {
				return fmt.Errorf("commit deferred projection: %w", commitErr)
			}
			return &DeferredProjectionError{EventID: event.EventID}
		}
		return err
	}
	return tx.Commit()
}

func projectRecoveryOrderContext(ctx context.Context, tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		OrderID      string `json:"order_id"`
		BuyerID      string `json:"buyer_id"`
		SellerID     string `json:"seller_id"`
		SellerUserID string `json:"seller_user_id"`
		GigID        string `json:"gig_id"`
		PackageID    string `json:"package_id"`
		Status       string `json:"status"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode order context: %w", err)
	}
	if payload.OrderID == "" {
		payload.OrderID = event.AggregateID
	}
	if payload.SellerID == "" {
		payload.SellerID = payload.SellerUserID
	}
	// Order creation is emitted before the participant-enriched snapshot.
	// It is valid CDC, but cannot provide fallback chat context yet.
	if payload.SellerID == "" || payload.BuyerID == "" || payload.OrderID == "" {
		return nil
	}
	identityPayload, err := json.Marshal(struct {
		OrderID   string `json:"order_id"`
		BuyerID   string `json:"buyer_id"`
		SellerID  string `json:"seller_id"`
		GigID     string `json:"gig_id"`
		PackageID string `json:"package_id"`
	}{payload.OrderID, payload.BuyerID, payload.SellerID, payload.GigID, payload.PackageID})
	if err != nil {
		return fmt.Errorf("encode recovery order identities: %w", err)
	}
	normalized, err := normalizeProjectionIDs(ctx, tx, events.Envelope{
		AggregateType: "orders",
		AggregateID:   payload.OrderID,
		Payload:       identityPayload,
	})
	if err != nil {
		return fmt.Errorf("resolve recovery order identities: %w", err)
	}
	if err := json.Unmarshal(normalized.Payload, &payload); err != nil {
		return fmt.Errorf("decode normalized recovery order identities: %w", err)
	}
	orderID, err := strconv.ParseInt(payload.OrderID, 10, 64)
	if err != nil {
		return fmt.Errorf("parse normalized recovery order ID: %w", err)
	}
	buyerID, err := strconv.ParseInt(payload.BuyerID, 10, 64)
	if err != nil {
		return fmt.Errorf("parse normalized recovery buyer ID: %w", err)
	}
	sellerID, err := strconv.ParseInt(payload.SellerID, 10, 64)
	if err != nil {
		return fmt.Errorf("parse normalized recovery seller ID: %w", err)
	}
	if payload.Status == "" {
		payload.Status = "open"
	}
	payload.Status = (OrderStatusMapper{}).ToMonolith(payload.Status)
	var gigID, packageID *int64
	if payload.GigID != "" {
		value, parseErr := strconv.ParseInt(payload.GigID, 10, 64)
		if parseErr != nil {
			return fmt.Errorf("parse normalized recovery gig ID: %w", parseErr)
		}
		gigID = &value
	}
	if payload.PackageID != "" {
		value, parseErr := strconv.ParseInt(payload.PackageID, 10, 64)
		if parseErr != nil {
			return fmt.Errorf("parse normalized recovery package ID: %w", parseErr)
		}
		packageID = &value
	}
	return persistence.UpsertRecoveryOrderContext(ctx, tx, orderID, buyerID, sellerID, gigID, packageID, payload.Status)
}

func project(tx *sqlx.Tx, event events.Envelope) error {
	// Debezium/outbox bridges may encode the payload once more inside the
	// envelope, while direct canonical publishers send an object. Normalize
	// both wire representations before dispatching to the shared repositories.
	trimmedPayload := strings.TrimSpace(string(event.Payload))
	if strings.HasPrefix(trimmedPayload, "\"") {
		var encoded string
		if err := json.Unmarshal(event.Payload, &encoded); err != nil {
			return fmt.Errorf("decode encoded migration payload: %w", err)
		}
		event.Payload = json.RawMessage(encoded)
	}
	if event.Operation == "deactivated" {
		ctx := context.Background()
		gigRepo := persistence.NewGigRepository(tx)
		var err error
		switch event.EventType {
		case "gig-service.gigs.changed":
			err = gigRepo.DeleteGig(ctx, event.AggregateID)
		case "gig-service.gig_packages.changed":
			err = gigRepo.DeletePackage(ctx, event.AggregateID)
		case "gig-service.gig_questions.changed":
			err = gigRepo.DeleteQuestion(ctx, event.AggregateID)
		case "gig-service.gig_media.changed":
			err = gigRepo.DeleteMedia(ctx, event.AggregateID)
		case "file-service.files.changed":
			err = persistence.NewFileRepository(tx).DeleteProjection(ctx, event.AggregateID)
		case "chat-service.chat.changed":
			err = persistence.NewChatRepository(tx).DeleteChat(ctx, event.AggregateID)
		case "order-service.orders.changed":
			var child struct {
				OrderID      string `json:"order_id"`
				QuestionID   string `json:"question_id"`
				FileID       string `json:"file_id"`
				AttachmentID string `json:"attachment_id"`
			}
			if unmarshalErr := json.Unmarshal(event.Payload, &child); unmarshalErr != nil {
				return fmt.Errorf("decode order deactivation projection: %w", unmarshalErr)
			}
			repo := persistence.NewOrderRepository(tx)
			switch {
			case child.QuestionID != "":
				err = repo.DeleteRequirementAnswer(ctx, child.OrderID, child.QuestionID)
			case child.AttachmentID != "":
				err = repo.DeleteAttachment(ctx, child.OrderID, child.AttachmentID)
			case child.FileID != "":
				err = repo.DeleteDeliveryFile(ctx, child.OrderID, child.FileID)
			default:
				err = repo.Delete(ctx, event.AggregateID)
			}
		case "review-service.reviews.changed":
			err = persistence.NewReviewRepositoryWithExecutor(tx).DeleteWithExecutor(ctx, tx, event.AggregateID)
		case "payment-service.payment_intents.changed":
			err = persistence.NewPaymentRepository(tx).DeleteProjection(ctx, "payment_intents", "payment_intent_id", event.AggregateID)
		case "payment-service.payment_releases.changed":
			err = persistence.NewPaymentRepository(tx).DeleteProjection(ctx, "payment_releases", "payment_release_id", event.AggregateID)
		case "payment-service.payment_webhook_events.changed":
			err = persistence.NewPaymentRepository(tx).DeleteProjection(ctx, "payment_webhook_events", "event_id", event.AggregateID)
		case "payment-service.connect_accounts.changed":
			err = persistence.NewPaymentRepository(tx).DeleteProjection(ctx, "connect_accounts", "user_id", event.AggregateID)
		}
		if err != nil {
			return fmt.Errorf("project gig deactivation: %w", err)
		}
		if (strings.HasSuffix(event.EventType, ".changed") &&
			!strings.HasPrefix(event.EventType, "order-saga-service.") &&
			!strings.HasPrefix(event.EventType, "registration-saga-service.") &&
			!strings.HasPrefix(event.EventType, "auth-service.")) || strings.HasPrefix(event.EventType, "gig-service.") {
			return nil
		}
	}
	if strings.HasPrefix(event.EventType, "auth.credentials.") {
		return projectAuth(tx, event)
	}
	if strings.Contains(event.EventType, "email_verification_codes") {
		return projectVerificationCode(tx, event)
	}
	if strings.Contains(event.EventType, "refresh_tokens") {
		return projectRefreshToken(tx, event)
	}
	if strings.Contains(event.EventType, "auth_user_roles") || strings.HasSuffix(event.EventType, "role.assigned") {
		return projectUserRole(tx, event)
	}
	if event.EventType == "order-service.orders.changed" {
		return projectOrder(tx, event)
	}
	if event.EventType == "gig-service.gigs.changed" {
		return projectGig(tx, event)
	}
	if event.EventType == "gig-service.gig_packages.changed" {
		return projectGigPackage(tx, event)
	}
	if event.EventType == "gig-service.gig_questions.changed" {
		return projectGigQuestion(tx, event)
	}
	if event.EventType == "gig-service.gig_media.changed" {
		return projectGigMedia(tx, event)
	}
	if event.EventType == "payment-service.payment_intents.changed" {
		return projectPaymentIntent(tx, event)
	}
	if event.EventType == "payment-service.connect_accounts.changed" {
		return projectConnectAccount(tx, event)
	}
	if event.EventType == "payment-service.payment_webhook_events.changed" {
		return projectPaymentWebhookEvent(tx, event)
	}
	if event.EventType == "payment-service.payment_releases.changed" {
		return projectPaymentRelease(tx, event)
	}
	if event.EventType == "review-service.reviews.changed" {
		return projectReview(tx, event)
	}
	if event.EventType == "chat-service.chat.changed" {
		return projectChat(tx, event)
	}
	if event.EventType == "file-service.files.changed" {
		return projectFile(tx, event)
	}
	if event.EventType == "registration-saga-service.registration.changed" {
		return projectRegistrationSaga(tx, event)
	}
	if event.EventType == "order-saga-service.order_saga.changed" {
		return projectOrderSaga(tx, event)
	}
	if !strings.HasPrefix(event.EventType, "user.profile.") {
		return projectUnmapped(tx, event)
	}
	var payload struct {
		UserID    string `json:"user_id"`
		Username  string `json:"username"`
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Email     string `json:"email"`
		About     string `json:"about"`
		AvatarID  string `json:"avatar_id"`
		AvatarURL string `json:"avatar_url"`
		IsActive  bool   `json:"is_active"`
		Status    string `json:"status"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode user projection: %w", err)
	}
	if payload.UserID == "" {
		payload.UserID = event.AggregateID
	}
	// Keep this projection boundary defensive: profile payloads can arrive from
	// older producers without passing through the generic JSON normalizer.
	ids, idsErr := persistence.NewProjectionIdentityResolver(tx)
	if idsErr != nil {
		return idsErr
	}
	if numericID, resolveErr := ids.ResolveExternalID(context.Background(), "user", payload.UserID); resolveErr == nil {
		payload.UserID = fmt.Sprintf("%d", numericID)
	}
	if payload.AvatarID != "" {
		avatarID, resolveErr := ids.ResolveExternalID(context.Background(), "file", payload.AvatarID)
		if resolveErr != nil {
			return fmt.Errorf("resolve profile avatar: %w", resolveErr)
		}
		payload.AvatarID = fmt.Sprintf("%d", avatarID)
	}
	var userFields map[string]json.RawMessage
	if err := json.Unmarshal(event.Payload, &userFields); err != nil {
		return fmt.Errorf("decode user projection fields: %w", err)
	}
	if event.EventType == "user.profile.deactivated" || event.Operation == "deactivated" {
		if err := persistence.NewAuthRepository(tx).DeactivateProfile(context.Background(), payload.UserID); err != nil {
			return fmt.Errorf("project user profile deactivation: %w", err)
		}
		return nil
	}
	_, activePresent := userFields["is_active"]
	err := persistence.NewAuthRepository(tx).UpsertProfile(context.Background(), persistence.ProfileRecord{UserID: payload.UserID, Email: payload.Email, Username: payload.Username, FirstName: payload.FirstName, Surname: payload.LastName, AvatarID: payload.AvatarID, AvatarURL: payload.AvatarURL, About: payload.About, IsActive: payload.IsActive, IsActiveSet: activePresent, Status: payload.Status})
	if err != nil {
		return fmt.Errorf("project user profile: %w", err)
	}
	return nil
}

func projectUnmapped(tx *sqlx.Tx, event events.Envelope) error {
	err := persistence.NewMigrationRepository(tx).StoreFallback(context.Background(), event.EventID, event.EventType, event.SourceService, event.AggregateType, event.AggregateID, event.AggregateVersion, event.Payload, event.OccurredAt)
	if err != nil {
		return fmt.Errorf("project unmapped migration event: %w", err)
	}
	return nil
}

func projectChat(tx *sqlx.Tx, event events.Envelope) error {
	return projectChatWithIDs(tx, event, false)
}

func projectChatNumeric(tx *sqlx.Tx, event events.Envelope) error {
	return projectChatWithIDs(tx, event, true)
}

func projectChatWithIDs(tx *sqlx.Tx, event events.Envelope, numeric bool) error {
	var payload struct {
		OrderID         string          `json:"order_id"`
		BuyerID         string          `json:"buyer_id"`
		SellerID        string          `json:"seller_id"`
		Status          string          `json:"status"`
		CloseReason     string          `json:"close_reason"`
		LastMessageAt   any             `json:"last_message_at"`
		MessageID       string          `json:"message_id"`
		SenderUserID    string          `json:"sender_user_id"`
		MessageType     string          `json:"message_type"`
		Ciphertext      string          `json:"ciphertext"`
		HasText         bool            `json:"has_text"`
		Deleted         bool            `json:"deleted"`
		Edited          bool            `json:"edited"`
		AttachmentsJSON chatAttachments `json:"attachments_json"`
		CreatedAt       string          `json:"created_at"`
		UpdatedAt       string          `json:"updated_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode chat projection: %w", err)
	}
	if payload.OrderID == "" {
		payload.OrderID = event.AggregateID
	}
	chatRepo := persistence.NewChatRepository(tx)
	if payload.MessageID != "" && (payload.BuyerID == "" || payload.SellerID == "") {
		lookupOrderID := payload.OrderID
		var err error
		if numeric {
			lookupOrderID, err = numericProjectionID(tx, "order", lookupOrderID)
			if err != nil {
				return fmt.Errorf("resolve chat message order id: %w", err)
			}
		}
		payload.BuyerID, payload.SellerID, err = chatRepo.Participants(context.Background(), lookupOrderID)
		if err != nil {
			return fmt.Errorf("resolve chat message participants: %w", err)
		}
		payload.OrderID = lookupOrderID
	}
	if payload.OrderID == "" || payload.BuyerID == "" || payload.SellerID == "" {
		return projectUnmapped(tx, event)
	}
	var err error
	if numeric {
		if payload.OrderID, err = numericProjectionID(tx, "order", payload.OrderID); err != nil {
			return fmt.Errorf("resolve chat order id: %w", err)
		}
		if payload.BuyerID, err = numericProjectionID(tx, "user", payload.BuyerID); err != nil {
			return fmt.Errorf("resolve chat buyer id: %w", err)
		}
		if payload.SellerID, err = numericProjectionID(tx, "user", payload.SellerID); err != nil {
			return fmt.Errorf("resolve chat seller id: %w", err)
		}
	}
	if payload.Status == "" {
		payload.Status = "open"
	}
	if numeric {
		if err := persistence.EnsureNumericChatOrder(context.Background(), tx, payload.OrderID, payload.BuyerID, payload.SellerID); err != nil {
			return fmt.Errorf("materialize numeric chat references: %w", err)
		}
	}
	err = chatRepo.UpsertChat(context.Background(), persistence.ChatRecord{OrderID: payload.OrderID, BuyerID: payload.BuyerID, SellerID: payload.SellerID, Status: payload.Status, CloseReason: payload.CloseReason, LastMessageAt: normalizeChatTimestamp(payload.LastMessageAt)})
	if err != nil {
		return fmt.Errorf("project chat: %w", err)
	}
	if payload.MessageID == "" {
		return nil
	}
	if numeric {
		if payload.MessageID, err = numericProjectionID(tx, "chat_message", payload.MessageID); err != nil {
			return fmt.Errorf("resolve chat message id: %w", err)
		}
		if payload.SenderUserID, err = numericProjectionID(tx, "user", payload.SenderUserID); err != nil {
			return fmt.Errorf("resolve chat sender id: %w", err)
		}
	}
	if payload.MessageType == "" {
		payload.MessageType = "text"
	}
	if payload.AttachmentsJSON == "" {
		payload.AttachmentsJSON = chatAttachments("[]")
	}
	createdAt := event.OccurredAt
	updatedAt := event.OccurredAt
	if payload.CreatedAt != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, payload.CreatedAt)
		if parseErr != nil {
			return projectUnmapped(tx, event)
		}
		createdAt = parsed
	}
	if payload.UpdatedAt != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, payload.UpdatedAt)
		if parseErr != nil {
			return projectUnmapped(tx, event)
		}
		updatedAt = parsed
	}
	messageRecord := persistence.ChatMessageRecord{OrderID: payload.OrderID, MessageID: payload.MessageID, SenderUserID: payload.SenderUserID, MessageType: payload.MessageType, Ciphertext: payload.Ciphertext, HasText: payload.HasText, Deleted: payload.Deleted, Edited: payload.Edited, AttachmentsJSON: string(payload.AttachmentsJSON), CreatedAt: createdAt, UpdatedAt: updatedAt}
	if event.Operation == "updated" {
		if payload.Deleted {
			if err := chatRepo.DeleteMessage(context.Background(), messageRecord); err != nil {
				return fmt.Errorf("project deleted chat message: %w", err)
			}
			return nil
		}
		if err := chatRepo.EditMessage(context.Background(), messageRecord); err != nil {
			return fmt.Errorf("project edited chat message: %w", err)
		}
		return nil
	}
	err = chatRepo.CreateMessage(context.Background(), messageRecord)
	if err != nil {
		return fmt.Errorf("project chat message: %w", err)
	}
	return nil
}

func normalizeChatTimestamp(value any) string {
	switch timestamp := value.(type) {
	case string:
		return timestamp
	case float64:
		if timestamp <= 0 {
			return ""
		}
		return time.UnixMilli(int64(timestamp)).UTC().Format(time.RFC3339Nano)
	default:
		return ""
	}
}

func numericProjectionID(tx *sqlx.Tx, entityType, value string) (string, error) {
	if _, err := strconv.ParseInt(value, 10, 64); err == nil {
		return value, nil
	}
	// Anonymous registration clients are intentionally bounded strings rather
	// than UUIDs. The legacy projection still needs a stable bigint, so derive
	// a deterministic UUID for the identity registry instead of rejecting the
	// event or writing the raw string into a bigint column.
	if _, err := uuid.Parse(value); err != nil {
		value = uuid.NewSHA1(uuid.Nil, []byte(entityType+":"+value)).String()
	}
	resolver, err := persistence.NewProjectionIdentityResolver(tx)
	if err != nil {
		return "", err
	}
	id, err := resolver.EnsureCanonicalIdentity(context.Background(), entityType, value)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(id, 10), nil
}

func projectFile(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		FileID      string `json:"file_id"`
		OwnerID     string `json:"owner_id"`
		Filename    string `json:"filename"`
		Extension   string `json:"extension"`
		ContentType string `json:"content_type"`
		Bucket      string `json:"bucket"`
		StoragePath string `json:"storage_path"`
		SizeBytes   int64  `json:"size_bytes"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode file projection: %w", err)
	}
	if payload.FileID == "" {
		payload.FileID = event.AggregateID
	}
	if payload.FileID == "" || payload.OwnerID == "" || payload.Filename == "" || payload.ContentType == "" || payload.Bucket == "" || payload.StoragePath == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewFileRepository(tx).UpsertProjection(context.Background(), payload.FileID, payload.OwnerID, payload.Filename, payload.Extension, payload.ContentType, payload.Bucket, payload.StoragePath, payload.SizeBytes)
	if err != nil {
		return fmt.Errorf("project file: %w", err)
	}
	return nil
}

func projectRegistrationSaga(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		RegistrationID string `json:"registration_id"`
		SessionID      string `json:"session_id"`
		ClientID       string `json:"client_id"`
		UserID         string `json:"user_id"`
		Email          string `json:"email"`
		Username       string `json:"username"`
		Status         string `json:"status"`
		StepKey        string `json:"step_key"`
		CreatedAt      string `json:"created_at"`
		UpdatedAt      string `json:"updated_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode registration saga projection: %w", err)
	}
	if payload.RegistrationID == "" {
		payload.RegistrationID = event.AggregateID
	}
	if payload.RegistrationID == "" || (payload.Status == "" && event.Operation != "deactivated") {
		return projectUnmapped(tx, event)
	}
	// PostgreSQL keeps denormalized lookup tables for email and username. CDC for
	// those secondary-index rows has no canonical session_id and uses the
	// indexed value as aggregate_id. It is not a registration-session
	// projection and must not be cast into the numeric session key.
	if payload.SessionID == "" && payload.ClientID == "" && payload.UserID == "" &&
		(payload.Email != "" || payload.Username != "") {
		return nil
	}
	hasSessionProjection := payload.SessionID != "" || payload.StepKey != "" || payload.ClientID != "" || payload.UserID != "" || payload.Email != "" || payload.Username != ""
	if payload.SessionID == "" {
		payload.SessionID = payload.RegistrationID
	}
	// Registration saga storage is part of the legacy numeric schema, while
	// PostgreSQL Debezium CDC carries UUIDv7 session and participant identities. Resolve
	// every identity before writing either the session or step projection.
	var err error
	if hasSessionProjection {
		if _, parseErr := uuid.Parse(payload.SessionID); parseErr == nil {
			if payload.SessionID, err = numericProjectionID(tx, "registration", payload.SessionID); err != nil {
				return fmt.Errorf("resolve registration session id: %w", err)
			}
		}
		if payload.ClientID != "" {
			// client_id is allowed to be the anonymous client key used by the
			// registration flow (for example, seller<timestamp>), not only a
			// UUID. Resolve every non-numeric value before writing the legacy
			// bigint projection column.
			if payload.ClientID, err = numericProjectionID(tx, "registration_client", payload.ClientID); err != nil {
				return fmt.Errorf("resolve registration client id: %w", err)
			}
		}
		if payload.UserID != "" {
			if _, parseErr := uuid.Parse(payload.UserID); parseErr == nil {
				if payload.UserID, err = numericProjectionID(tx, "user", payload.UserID); err != nil {
					return fmt.Errorf("resolve registration user id: %w", err)
				}
			}
		}
	}
	sagaRepo := persistence.NewSagaProjectionRepository(tx)
	// PostgreSQL DELETE postimages may retain only the partition identity while
	// nullable business columns are null. Dispatch deletion by the stable
	// session identity before checking the populated-column branch.
	if event.Operation == "deactivated" && payload.SessionID != "" && payload.StepKey == "" {
		return sagaRepo.DeleteRegistrationSagaSession(context.Background(), payload.SessionID)
	}
	if payload.StepKey != "" {
		if event.Operation == "deactivated" {
			return sagaRepo.DeleteRegistrationSagaStep(context.Background(), payload.SessionID, payload.StepKey)
		}
		// PostgreSQL Debezium CDC emits the registration session and its step as separate
		// rows. A step event is still sufficient to materialize the session
		// identity; later session CDC events fill the optional user fields.
		// Keeping the shell idempotent prevents the monolith projection audit
		// from treating valid registration sessions as missing.
		if err := sagaRepo.UpsertRegistrationSagaSession(context.Background(), persistence.RegistrationSagaSessionProjection{
			SessionID: payload.SessionID,
			Status:    payload.Status,
			CreatedAt: payload.CreatedAt,
			UpdatedAt: payload.UpdatedAt,
		}); err != nil {
			return fmt.Errorf("project registration saga session shell: %w", err)
		}
		if err := sagaRepo.UpsertRegistrationSagaStep(context.Background(), persistence.RegistrationSagaStepProjection{SessionID: payload.SessionID, StepKey: payload.StepKey, Status: payload.Status, CreatedAt: payload.CreatedAt, UpdatedAt: payload.UpdatedAt}); err != nil {
			return fmt.Errorf("project registration saga step: %w", err)
		}
		return nil
	}
	if payload.Email != "" || payload.Username != "" || payload.ClientID != "" || payload.UserID != "" {
		if event.Operation == "deactivated" {
			return sagaRepo.DeleteRegistrationSagaSession(context.Background(), payload.SessionID)
		}
		if err := sagaRepo.UpsertRegistrationSagaSession(context.Background(), persistence.RegistrationSagaSessionProjection{SessionID: payload.SessionID, ClientID: payload.ClientID, UserID: payload.UserID, Email: payload.Email, Username: payload.Username, Status: payload.Status, CreatedAt: payload.CreatedAt, UpdatedAt: payload.UpdatedAt}); err != nil {
			return fmt.Errorf("project registration saga session: %w", err)
		}
		return nil
	}
	err = persistence.NewSagaProjectionRepository(tx).UpsertRegistration(context.Background(), payload.RegistrationID, payload.Status, event.Payload, event.AggregateVersion)
	if err != nil {
		return fmt.Errorf("project registration saga: %w", err)
	}
	return nil
}

func projectOrderSaga(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		SagaID               string `json:"saga_id"`
		OrderID              string `json:"order_id"`
		BuyerID              string `json:"buyer_id"`
		SellerID             string `json:"seller_id"`
		SellerUsername       string `json:"seller_username"`
		BuyerEmail           string `json:"buyer_email"`
		RealtimeConnectionID string `json:"realtime_connection_id"`
		GigID                string `json:"gig_id"`
		GigTitle             string `json:"gig_title"`
		PictureFileID        string `json:"picture_file_id"`
		PackageID            string `json:"package_id"`
		PackageTier          string `json:"package_tier"`
		PackageDescription   string `json:"package_description"`
		PackageDeliveryDays  int    `json:"package_delivery_days"`
		PriceCents           int64  `json:"price_cents"`
		Currency             string `json:"currency"`
		Status               string `json:"status"`
		StepKey              string `json:"step_key"`
		Attempt              int    `json:"attempt"`
		MaxAttempts          int    `json:"max_attempts"`
		NextAttemptAt        string `json:"next_attempt_at"`
		LockedUntil          string `json:"locked_until"`
		LastError            string `json:"last_error"`
		IdempotencyKey       string `json:"idempotency_key"`
		CreatedAt            string `json:"created_at"`
		UpdatedAt            string `json:"updated_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode order saga projection: %w", err)
	}
	identity, err := persistence.NewProjectionIdentityResolver(tx)
	if err != nil {
		return fmt.Errorf("create order saga projection identity resolver: %w", err)
	}
	resolve := func(entity, value string) (string, error) {
		if value == "" || strings.Trim(value, "0123456789") == "" {
			return value, nil
		}
		if _, parseErr := uuid.Parse(value); parseErr != nil {
			return value, nil
		}
		id, resolveErr := identity.ResolveExternalID(context.Background(), entity, value)
		if resolveErr != nil {
			return "", resolveErr
		}
		return strconv.FormatInt(id, 10), nil
	}
	if payload.OrderID == "" {
		payload.OrderID = event.AggregateID
	}
	if event.Operation != "deactivated" && (payload.OrderID == "" || payload.Status == "") {
		return fmt.Errorf("order saga projection payload incomplete: event_id=%s saga_id=%s order_id=%s status=%s", event.EventID, payload.SagaID, payload.OrderID, payload.Status)
	}
	// Order-saga uses UUIDv7 identifiers, while the legacy projection tables use
	// numeric foreign keys. Resolve every UUID at the projection boundary; the
	// old implementation passed UUIDs directly to ::bigint casts, causing the
	// Kafka consumer to retry/commit without creating the session.
	identities := []struct {
		entity string
		value  *string
	}{
		{"order_saga", &payload.SagaID},
		{"order", &payload.OrderID},
		{"user", &payload.BuyerID},
		{"user", &payload.SellerID},
		{"gig", &payload.GigID},
		{"file", &payload.PictureFileID},
		{"package", &payload.PackageID},
	}
	if payload.SagaID != "" {
		for _, identityRef := range identities {
			resolved, resolveErr := resolve(identityRef.entity, *identityRef.value)
			if resolveErr != nil {
				return fmt.Errorf("resolve order saga %s identity: %w", identityRef.entity, resolveErr)
			}
			*identityRef.value = resolved
		}
	}
	sagaRepo := persistence.NewSagaProjectionRepository(tx)
	// PostgreSQL DELETE postimages can contain saga_id but no other session fields.
	// Delete by identity before deciding whether this is a populated upsert.
	if event.Operation == "deactivated" && payload.SagaID != "" && payload.StepKey == "" {
		return sagaRepo.DeleteOrderSagaSession(context.Background(), payload.SagaID)
	}
	if payload.SagaID != "" && payload.StepKey != "" {
		if event.Operation == "deactivated" {
			return sagaRepo.DeleteOrderSagaStep(context.Background(), payload.SagaID, payload.StepKey)
		}
		if err := sagaRepo.UpsertOrderSagaStep(context.Background(), persistence.OrderSagaStepProjection{SagaID: payload.SagaID, StepKey: payload.StepKey, Status: payload.Status, Attempt: payload.Attempt, MaxAttempts: payload.MaxAttempts, NextAttemptAt: payload.NextAttemptAt, LockedUntil: payload.LockedUntil, LastError: payload.LastError, IdempotencyKey: payload.IdempotencyKey, CreatedAt: payload.CreatedAt, UpdatedAt: payload.UpdatedAt}); err != nil {
			return fmt.Errorf("project order saga step: %w", err)
		}
		return nil
	}
	if payload.SagaID != "" {
		if event.Operation == "deactivated" {
			return sagaRepo.DeleteOrderSagaSession(context.Background(), payload.SagaID)
		}
		if err := sagaRepo.UpsertOrderSagaSession(context.Background(), persistence.OrderSagaSessionProjection{SagaID: payload.SagaID, OrderID: payload.OrderID, BuyerID: payload.BuyerID, SellerID: payload.SellerID, SellerUsername: payload.SellerUsername, BuyerEmail: payload.BuyerEmail, RealtimeConnectionID: payload.RealtimeConnectionID, GigID: payload.GigID, GigTitle: payload.GigTitle, PictureFileID: payload.PictureFileID, PackageID: payload.PackageID, PackageTier: payload.PackageTier, PackageDescription: payload.PackageDescription, PackageDeliveryDays: payload.PackageDeliveryDays, PriceCents: payload.PriceCents, Currency: payload.Currency, Status: payload.Status, CreatedAt: payload.CreatedAt, UpdatedAt: payload.UpdatedAt}); err != nil {
			return fmt.Errorf("project order saga session: %w", err)
		}
		return nil
	}
	err = persistence.NewSagaProjectionRepository(tx).UpsertOrder(context.Background(), payload.OrderID, payload.Status, event.Payload, event.AggregateVersion)
	if err != nil {
		return fmt.Errorf("project order saga: %w", err)
	}
	return nil
}

func projectGig(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		GigID                string `json:"gig_id"`
		FreelancerID         string `json:"freelancer_id"`
		SellerUserID         string `json:"seller_user_id"`
		SellerUsername       string `json:"seller_username"`
		Slug                 string `json:"slug"`
		Status               string `json:"status"`
		Title                string `json:"title"`
		ShortInfo            string `json:"short_info"`
		Description          string `json:"description"`
		CategoryID           int    `json:"category_id"`
		Currency             string `json:"currency"`
		PictureFileID        string `json:"picture_file_id"`
		BasicInfoComplete    bool   `json:"basic_info_completed"`
		PackagesComplete     bool   `json:"packages_completed"`
		RequirementsComplete bool   `json:"requirements_completed"`
		MediaComplete        bool   `json:"media_completed"`
		PublishedAt          string `json:"published_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode gig projection: %w", err)
	}
	if payload.GigID == "" {
		payload.GigID = event.AggregateID
	}
	// The aggregate identity is canonical for the entity row. CDC payloads
	// may contain a stale duplicated ID; after boundary normalization the
	// aggregate ID is the authoritative numeric mapping.
	if event.AggregateID != "" {
		payload.GigID = event.AggregateID
	}
	// A newly created draft is a valid projection even before basic info is
	// supplied. The gig service intentionally emits an initial event with empty
	// slug/status; the numeric repository stores those fields and later update
	// events fill them in. Treating this event as unmapped loses the monolith
	// row while still creating the ID mapping.
	if payload.GigID == "" || payload.SellerUserID == "" && payload.FreelancerID == "" {
		return projectUnmapped(tx, event)
	}
	if payload.SellerUserID == "" {
		payload.SellerUserID = payload.FreelancerID
	}
	identity, err := persistence.NewProjectionIdentityResolver(tx)
	if err != nil {
		return fmt.Errorf("create gig projection identity resolver: %w", err)
	}
	gigID, err := identity.ResolveExternalID(context.Background(), "gig", payload.GigID)
	if err != nil {
		return fmt.Errorf("resolve gig projection identity: %w", err)
	}
	sellerID, err := identity.ResolveExternalID(context.Background(), "user", payload.SellerUserID)
	if err != nil {
		return fmt.Errorf("resolve gig seller projection identity: %w", err)
	}
	if payload.Slug == "" {
		// Legacy services.slug is NOT NULL/UNIQUE, while a new microservice
		// draft intentionally emits no public slug yet. Keep the projection
		// insertable with a deterministic internal value; a later slug event
		// replaces it through the normal upsert path.
		payload.Slug = "migration-gig-" + strconv.FormatInt(gigID, 10)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(event.Payload, &fields); err != nil {
		return fmt.Errorf("decode gig projection fields: %w", err)
	}
	_, categorySet := fields["category_id"]
	_, basicSet := fields["basic_info_completed"]
	_, packagesSet := fields["packages_completed"]
	_, requirementsSet := fields["requirements_completed"]
	_, mediaSet := fields["media_completed"]
	record := persistence.GigProjectionRecord{GigID: strconv.FormatInt(gigID, 10), SellerUserID: strconv.FormatInt(sellerID, 10), SellerUsername: payload.SellerUsername, Slug: payload.Slug, Status: payload.Status, Title: payload.Title, ShortInfo: payload.ShortInfo, Description: payload.Description, CategoryID: payload.CategoryID, Currency: payload.Currency, PictureFileID: payload.PictureFileID, PublishedAt: payload.PublishedAt, BasicInfoComplete: payload.BasicInfoComplete, PackagesComplete: payload.PackagesComplete, RequirementsComplete: payload.RequirementsComplete, MediaComplete: payload.MediaComplete, CategoryIDSet: categorySet, BasicInfoCompleteSet: basicSet, PackagesCompleteSet: packagesSet, RequirementsCompleteSet: requirementsSet, MediaCompleteSet: mediaSet, CreateOnly: event.Operation == "created"}
	// A create event can arrive after update events because Kafka delivery is
	// partition/order dependent across producers. Never let that late create
	// replace an already projected gig with its initial state.
	err = persistence.NewGigRepository(tx).UpsertNumericProjection(context.Background(), record)
	if err != nil {
		return fmt.Errorf("project gig: %w", err)
	}
	return nil
}

func projectGigPackage(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		PackageID    string `json:"package_id"`
		GigID        string `json:"gig_id"`
		Tier         string `json:"tier"`
		Description  string `json:"description"`
		DeliveryDays int    `json:"delivery_days"`
		PriceCents   int    `json:"price_cents"`
		SortOrder    int    `json:"sort_order"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode gig package projection: %w", err)
	}
	if payload.PackageID == "" {
		payload.PackageID = event.AggregateID
	}
	if payload.PackageID == "" || payload.GigID == "" || payload.Tier == "" {
		// Preserve the canonical event even when a CDC fixture does not carry
		// enough fields to satisfy the legacy relational row contract.
		return projectUnmapped(tx, event)
	}
	err := persistence.NewGigRepository(tx).UpsertPackage(context.Background(), payload.PackageID, payload.GigID, payload.Tier, payload.Description, payload.DeliveryDays, payload.PriceCents, payload.SortOrder)
	if err != nil {
		return fmt.Errorf("project gig package package_id=%s gig_id=%s: %w", payload.PackageID, payload.GigID, err)
	}
	return nil
}

func projectGigQuestion(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		QuestionID string `json:"question_id"`
		GigID      string `json:"gig_id"`
		Content    string `json:"content"`
		SortOrder  int    `json:"sort_order"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode gig question projection: %w", err)
	}
	if payload.QuestionID == "" {
		payload.QuestionID = event.AggregateID
	}
	if payload.QuestionID == "" || payload.GigID == "" || payload.Content == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewGigRepository(tx).UpsertQuestion(context.Background(), payload.QuestionID, payload.GigID, payload.Content, payload.SortOrder)
	if err != nil {
		return fmt.Errorf("project gig question: %w", err)
	}
	return nil
}

func projectGigMedia(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		MediaID   string `json:"media_id"`
		GigID     string `json:"gig_id"`
		FileID    string `json:"file_id"`
		URL       string `json:"url"`
		SortOrder int    `json:"sort_order"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode gig media projection: %w", err)
	}
	if payload.MediaID == "" {
		payload.MediaID = event.AggregateID
	}
	if payload.MediaID == "" || payload.GigID == "" || payload.FileID == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewGigRepository(tx).UpsertMedia(context.Background(), payload.MediaID, payload.GigID, payload.FileID, payload.URL, payload.SortOrder)
	if err != nil {
		return fmt.Errorf("project gig media: %w", err)
	}
	return nil
}

func projectOrder(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		OrderID               string  `json:"order_id"`
		SagaID                string  `json:"saga_id"`
		BuyerID               string  `json:"buyer_id"`
		SellerID              string  `json:"seller_id"`
		SellerUserID          string  `json:"seller_user_id"`
		SellerUsername        string  `json:"seller_username"`
		GigID                 string  `json:"gig_id"`
		PackageID             string  `json:"package_id"`
		Status                string  `json:"status"`
		IdempotencyKey        string  `json:"idempotency_key"`
		PaymentIntentID       string  `json:"payment_intent_id"`
		PaymentReleaseID      string  `json:"payment_release_id"`
		FailureReason         string  `json:"failure_reason"`
		DeliveredAt           string  `json:"delivered_at"`
		CompletedAt           string  `json:"completed_at"`
		DisputedAt            string  `json:"disputed_at"`
		BuyerResponseDeadline string  `json:"buyer_response_deadline"`
		RevisionCountUsed     int32   `json:"revision_count_used"`
		GigTitle              string  `json:"gig_title"`
		PictureFileID         string  `json:"picture_file_id"`
		PackageTier           string  `json:"package_tier"`
		PackageDescription    string  `json:"package_description"`
		PackageDeliveryDays   int32   `json:"package_delivery_days"`
		PriceCents            int64   `json:"price_cents"`
		Currency              string  `json:"currency"`
		QuestionID            string  `json:"question_id"`
		Text                  string  `json:"text"`
		Type                  string  `json:"type"`
		Required              bool    `json:"required"`
		OptionsJSON           string  `json:"options_json"`
		AnswerValue           *string `json:"answer_value"`
		Message               *string `json:"message"`
		DeliveryMessage       *string `json:"delivery_message"`
		FileID                string  `json:"file_id"`
		AttachmentID          string  `json:"attachment_id"`
		SortOrder             int32   `json:"sort_order"`
		Reason                string  `json:"reason"`
		InitiatorID           string  `json:"initiator_user_id"`
		InitiatorRole         string  `json:"initiator_role"`
		DisputeType           string  `json:"dispute_type"`
		CreatedAt             string  `json:"created_at"`
		UpdatedAt             string  `json:"updated_at"`
		CheckoutURL           string  `json:"checkout_url"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode order projection: %w", err)
	}
	if payload.OrderID == "" {
		payload.OrderID = event.AggregateID
	}
	if payload.SellerUserID == "" {
		payload.SellerUserID = payload.SellerID
	}
	payload.Status = (OrderStatusMapper{}).ToMonolith(payload.Status)
	repo := persistence.NewOrderRepository(tx)
	createdAt := event.OccurredAt
	updatedAt := event.OccurredAt
	if payload.CreatedAt != "" {
		parsed, err := time.Parse(time.RFC3339Nano, payload.CreatedAt)
		if err != nil {
			return projectUnmapped(tx, event)
		}
		createdAt = parsed
	}
	if payload.UpdatedAt != "" {
		parsed, err := time.Parse(time.RFC3339Nano, payload.UpdatedAt)
		if err != nil {
			return projectUnmapped(tx, event)
		}
		updatedAt = parsed
	}
	// The bridge uses the order aggregate event type for every order-service
	// table. Detect child-shaped payloads before validating order-header fields.
	switch {
	case payload.QuestionID != "" && payload.Text != "":
		return repo.UpsertQuestionSnapshot(context.Background(), payload.OrderID, payload.QuestionID, payload.Text, payload.Type, payload.Required, payload.OptionsJSON, payload.SortOrder, createdAt)
	case payload.QuestionID != "" && payload.AnswerValue != nil:
		return repo.UpsertRequirementAnswer(context.Background(), payload.OrderID, payload.QuestionID, *payload.AnswerValue, createdAt)
	case payload.CheckoutURL != "" && payload.OrderID != "":
		return persistence.NewPaymentRepository(tx).UpsertCheckoutSession(context.Background(), payload.OrderID, payload.CheckoutURL)
	case payload.Message != nil && payload.OrderID != "":
		return repo.UpsertBuyerMessage(context.Background(), payload.OrderID, *payload.Message, createdAt, updatedAt)
	case payload.DeliveryMessage != nil && payload.OrderID != "":
		return repo.UpsertDeliveryProjection(context.Background(), payload.OrderID, payload.SellerID, *payload.DeliveryMessage, createdAt)
	case payload.AttachmentID != "":
		return repo.UpsertAttachment(context.Background(), payload.OrderID, payload.AttachmentID, payload.FileID, payload.SortOrder, createdAt)
	case payload.FileID != "" && payload.OrderID != "":
		return repo.UpsertDeliveryFile(context.Background(), payload.OrderID, payload.FileID, payload.SortOrder, createdAt)
	case payload.Reason != "" && payload.OrderID != "" && payload.BuyerID != "" && payload.InitiatorID == "" && payload.DisputeType == "":
		return repo.UpsertRevisionProjection(context.Background(), payload.OrderID, payload.BuyerID, payload.Reason, createdAt)
	case payload.Reason != "" && payload.OrderID != "" && payload.InitiatorID != "":
		return repo.UpsertDisputeProjection(context.Background(), payload.OrderID, payload.BuyerID, payload.Reason, payload.InitiatorID, payload.InitiatorRole, payload.DisputeType, createdAt)
	}
	// The order-service outbox trigger uses the same canonical event type for
	// order_gig_snapshot rows. Those CDC payloads contain snapshot fields but no
	// buyer/status columns; project them through the shared order repository.
	if payload.BuyerID == "" && payload.GigTitle != "" && payload.GigID != "" && payload.PackageID != "" {
		err := repo.CreateSnapshot(context.Background(), tx, persistence.OrderSnapshotRecord{
			OrderID: payload.OrderID, GigID: payload.GigID, GigTitle: payload.GigTitle,
			PackageID: payload.PackageID, PackageTier: payload.PackageTier, PackageDescription: payload.PackageDescription,
			PackageDeliveryDays: payload.PackageDeliveryDays, PriceCents: payload.PriceCents, Currency: payload.Currency,
			SellerUsername: payload.SellerUsername, PictureFileID: payload.PictureFileID,
		}, event.OccurredAt)
		if err != nil {
			return fmt.Errorf("project order snapshot: %w", err)
		}
		return nil
	}
	if payload.OrderID == "" || payload.BuyerID == "" || payload.SellerUserID == "" || payload.GigID == "" || payload.PackageID == "" || payload.Status == "" || payload.IdempotencyKey == "" {
		// Historical/partial CDC rows are still durable migration input. Do not
		// retry them forever: preserve the canonical event for a later mapper
		// revision while allowing the Kafka consumer to advance.
		return projectUnmapped(tx, event)
	}
	err := persistence.NewOrderRepository(tx).Upsert(context.Background(), persistence.OrderRecord{OrderID: payload.OrderID, SagaID: payload.SagaID, BuyerID: payload.BuyerID, SellerUserID: payload.SellerUserID, SellerUsername: payload.SellerUsername, GigID: payload.GigID, PackageID: payload.PackageID, Status: payload.Status, IdempotencyKey: payload.IdempotencyKey, PaymentIntentID: payload.PaymentIntentID, PaymentReleaseID: payload.PaymentReleaseID, FailureReason: payload.FailureReason, DeliveredAt: payload.DeliveredAt, CompletedAt: payload.CompletedAt, DisputedAt: payload.DisputedAt, BuyerResponseDeadline: payload.BuyerResponseDeadline, RevisionCountUsed: payload.RevisionCountUsed, UpdatedAt: updatedAt})
	if err != nil {
		return fmt.Errorf("project order: %w", err)
	}
	return nil
}

func projectConnectAccount(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		UserID           string `json:"user_id"`
		StripeAccountID  string `json:"stripe_account_id"`
		Status           string `json:"status"`
		DetailsSubmitted bool   `json:"details_submitted"`
		ChargesEnabled   bool   `json:"charges_enabled"`
		PayoutsEnabled   bool   `json:"payouts_enabled"`
		DisabledReason   string `json:"disabled_reason"`
		OnboardingURL    string `json:"onboarding_url"`
		CreatedAt        string `json:"created_at"`
		UpdatedAt        string `json:"updated_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode connect account projection: %w", err)
	}
	if payload.UserID == "" {
		payload.UserID = event.AggregateID
	}
	if payload.UserID == "" || payload.StripeAccountID == "" || payload.Status == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewPaymentRepository(tx).UpsertConnectAccount(context.Background(), persistence.ConnectAccountProjection{UserID: payload.UserID, StripeAccountID: payload.StripeAccountID, Status: payload.Status, DetailsSubmitted: payload.DetailsSubmitted, ChargesEnabled: payload.ChargesEnabled, PayoutsEnabled: payload.PayoutsEnabled, DisabledReason: payload.DisabledReason, OnboardingURL: payload.OnboardingURL, CreatedAt: payload.CreatedAt, UpdatedAt: payload.UpdatedAt})
	if err != nil {
		return fmt.Errorf("project connect account: %w", err)
	}
	return nil
}

func projectPaymentIntent(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		PaymentIntentID  string `json:"payment_intent_id"`
		OrderID          string `json:"order_id"`
		Provider         string `json:"provider"`
		ProviderIntentID string `json:"provider_intent_id"`
		CheckoutURL      string `json:"checkout_url"`
		AmountCents      int64  `json:"amount_cents"`
		Currency         string `json:"currency"`
		Status           string `json:"status"`
		CreatedAt        string `json:"created_at"`
		UpdatedAt        string `json:"updated_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode payment projection: %w", err)
	}
	if payload.PaymentIntentID == "" || payload.OrderID == "" || payload.Provider == "" || payload.Currency == "" || payload.Status == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewPaymentRepository(tx).UpsertPaymentIntent(context.Background(), persistence.PaymentIntentProjection{PaymentIntentID: payload.PaymentIntentID, OrderID: payload.OrderID, Provider: payload.Provider, ProviderIntentID: payload.ProviderIntentID, CheckoutURL: payload.CheckoutURL, AmountCents: payload.AmountCents, Currency: payload.Currency, Status: payload.Status, CreatedAt: payload.CreatedAt, UpdatedAt: payload.UpdatedAt})
	if err != nil {
		return fmt.Errorf("project payment intent: %w", err)
	}
	return nil
}

func projectPaymentWebhookEvent(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		EventID         string `json:"event_id"`
		Provider        string `json:"provider"`
		OrderID         string `json:"order_id"`
		PaymentIntentID string `json:"payment_intent_id"`
		Status          string `json:"status"`
		PayloadJSON     string `json:"payload_json"`
		CreatedAt       string `json:"created_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode payment webhook projection: %w", err)
	}
	if payload.EventID == "" {
		payload.EventID = event.AggregateID
	}
	if payload.EventID == "" || payload.Provider == "" || payload.Status == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewPaymentRepository(tx).UpsertPaymentWebhook(context.Background(), persistence.PaymentWebhookProjection{EventID: payload.EventID, Provider: payload.Provider, OrderID: payload.OrderID, PaymentIntentID: payload.PaymentIntentID, Status: payload.Status, PayloadJSON: payload.PayloadJSON, CreatedAt: payload.CreatedAt})
	if err != nil {
		return fmt.Errorf("project payment webhook event: %w", err)
	}
	return nil
}

func projectPaymentRelease(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		PaymentReleaseID      string `json:"payment_release_id"`
		OrderID               string `json:"order_id"`
		PaymentIntentID       string `json:"payment_intent_id"`
		SellerUserID          string `json:"seller_user_id"`
		AmountCents           int64  `json:"amount_cents"`
		Currency              string `json:"currency"`
		FreelancerPercentage  int32  `json:"freelancer_percentage"`
		CustomerPercentage    int32  `json:"customer_percentage"`
		FreelancerAmountCents int64  `json:"freelancer_amount_cents"`
		CustomerAmountCents   int64  `json:"customer_amount_cents"`
		IdempotencyKey        string `json:"idempotency_key"`
		StripeTransferID      string `json:"stripe_transfer_id"`
		StripeRefundID        string `json:"stripe_refund_id"`
		Status                string `json:"status"`
		FailureReason         string `json:"failure_reason"`
		CreatedAt             string `json:"created_at"`
		UpdatedAt             string `json:"updated_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode payment release projection: %w", err)
	}
	if payload.PaymentReleaseID == "" {
		payload.PaymentReleaseID = event.AggregateID
	}
	if payload.PaymentReleaseID == "" || payload.OrderID == "" || payload.PaymentIntentID == "" || payload.SellerUserID == "" || payload.Currency == "" || payload.Status == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewPaymentRepository(tx).UpsertPaymentRelease(context.Background(), persistence.PaymentReleaseProjection{PaymentReleaseID: payload.PaymentReleaseID, OrderID: payload.OrderID, PaymentIntentID: payload.PaymentIntentID, SellerUserID: payload.SellerUserID, AmountCents: payload.AmountCents, Currency: payload.Currency, FreelancerPercentage: payload.FreelancerPercentage, CustomerPercentage: payload.CustomerPercentage, FreelancerAmountCents: payload.FreelancerAmountCents, CustomerAmountCents: payload.CustomerAmountCents, IdempotencyKey: payload.IdempotencyKey, StripeTransferID: payload.StripeTransferID, StripeRefundID: payload.StripeRefundID, Status: payload.Status, FailureReason: payload.FailureReason, CreatedAt: payload.CreatedAt, UpdatedAt: payload.UpdatedAt})
	if err != nil {
		return fmt.Errorf("project payment release: %w", err)
	}
	return nil
}

func projectReview(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		ReviewID       string `json:"review_id"`
		OrderID        string `json:"order_id"`
		GigID          string `json:"gig_id"`
		BuyerID        string `json:"buyer_id"`
		BuyerUsername  string `json:"buyer_username"`
		SellerUserID   string `json:"seller_user_id"`
		SellerID       string `json:"seller_id"`
		Content        string `json:"content"`
		Rating         int    `json:"rating"`
		SellerUsername string `json:"seller_username"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode review projection: %w", err)
	}
	if payload.SellerUserID == "" {
		payload.SellerUserID = payload.SellerID
	}
	if payload.ReviewID == "" || payload.OrderID == "" || payload.GigID == "" || payload.BuyerID == "" || payload.SellerUserID == "" {
		return projectUnmapped(tx, event)
	}
	err := persistence.NewReviewRepositoryWithExecutor(tx).UpsertWithExecutor(context.Background(), tx, persistence.ReviewRecord{ReviewID: payload.ReviewID, OrderID: payload.OrderID, GigID: payload.GigID, BuyerID: payload.BuyerID, BuyerUsername: payload.BuyerUsername, SellerUserID: payload.SellerUserID, Content: payload.Content, Rating: payload.Rating, SellerUsername: payload.SellerUsername, CreatedAt: time.Now().UTC()})
	if err != nil {
		return fmt.Errorf("project review: %w", err)
	}
	return nil
}

func projectAuth(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		UserID        string `json:"user_id"`
		Email         string `json:"email"`
		Username      string `json:"username"`
		PasswordHash  string `json:"password_hash"`
		EmailVerified bool   `json:"email_verified"`
		Status        string `json:"status"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode auth projection: %w", err)
	}
	if payload.UserID == "" {
		payload.UserID = event.AggregateID
	}
	if event.EventType == "auth.credentials.deactivated" || event.Operation == "deactivated" {
		if err := persistence.NewAuthRepository(tx).DeactivateServiceCredentials(context.Background(), payload.UserID); err != nil {
			return fmt.Errorf("project auth credential deactivation: %w", err)
		}
		err := persistence.NewAuthRepository(tx).DeactivateCredentials(context.Background(), payload.UserID)
		if err != nil {
			return fmt.Errorf("project auth deactivation: %w", err)
		}
		return nil
	}
	authRepo := persistence.NewAuthRepository(tx)
	if err := authRepo.UpsertServiceCredentials(context.Background(), persistence.ServiceCredentialRecord{UserID: payload.UserID, Email: payload.Email, Username: payload.Username, PasswordHash: payload.PasswordHash, EmailVerified: payload.EmailVerified, Status: payload.Status}); err != nil {
		return fmt.Errorf("project service auth credentials: %w", err)
	}
	err := authRepo.UpsertCredentials(context.Background(), payload.UserID, payload.Email, payload.Username)
	if err != nil {
		return fmt.Errorf("project auth credentials: %w", err)
	}
	return nil
}

func projectVerificationCode(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		ID        string `json:"email_verification_code_id"`
		UserID    string `json:"user_id"`
		TokenHash string `json:"token_hash"`
		ExpiresAt string `json:"expires_at"`
		UsedAt    string `json:"used_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode verification code projection: %w", err)
	}
	if payload.ID == "" {
		payload.ID = event.AggregateID
	}
	if payload.ID == "" || payload.UserID == "" || payload.TokenHash == "" || payload.ExpiresAt == "" {
		return projectUnmapped(tx, event)
	}
	if event.Operation == "deactivated" {
		return persistence.NewAuthRepository(tx).DeleteVerificationCode(context.Background(), payload.ID)
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, payload.ExpiresAt)
	if err != nil {
		return fmt.Errorf("parse verification expiry: %w", err)
	}
	var usedAt *time.Time
	if payload.UsedAt != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, payload.UsedAt)
		if parseErr != nil {
			return fmt.Errorf("parse verification used time: %w", parseErr)
		}
		usedAt = &parsed
	}
	return persistence.NewAuthRepository(tx).UpsertVerificationCode(context.Background(), persistence.VerificationCodeRecord{ID: payload.ID, UserID: payload.UserID, TokenHash: payload.TokenHash, ExpiresAt: expiresAt, UsedAt: usedAt})
}

func projectRefreshToken(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		ID        string `json:"refresh_token_id"`
		UserID    string `json:"user_id"`
		TokenHash string `json:"token_hash"`
		ExpiresAt string `json:"expires_at"`
		RevokedAt string `json:"revoked_at"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode refresh token projection: %w", err)
	}
	if payload.ID == "" {
		payload.ID = event.AggregateID
	}
	if payload.ID == "" || payload.UserID == "" || payload.TokenHash == "" || payload.ExpiresAt == "" {
		return projectUnmapped(tx, event)
	}
	if event.Operation == "deactivated" {
		return persistence.NewAuthRepository(tx).DeleteProjectedRefreshToken(context.Background(), payload.ID)
	}
	expiresAt, err := time.Parse(time.RFC3339Nano, payload.ExpiresAt)
	if err != nil {
		return fmt.Errorf("parse refresh expiry: %w", err)
	}
	var revokedAt *time.Time
	if payload.RevokedAt != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, payload.RevokedAt)
		if parseErr != nil {
			return fmt.Errorf("parse refresh revoked time: %w", parseErr)
		}
		revokedAt = &parsed
	}
	return persistence.NewAuthRepository(tx).UpsertRefreshToken(context.Background(), persistence.RefreshTokenRecord{ID: payload.ID, UserID: payload.UserID, TokenHash: payload.TokenHash, ExpiresAt: expiresAt, RevokedAt: revokedAt})
}

func projectUserRole(tx *sqlx.Tx, event events.Envelope) error {
	var payload struct {
		UserID string `json:"user_id"`
		Role   string `json:"role"`
	}
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		return fmt.Errorf("decode auth role projection: %w", err)
	}
	if payload.UserID == "" {
		payload.UserID = event.AggregateID
	}
	if payload.UserID == "" || payload.Role == "" {
		return projectUnmapped(tx, event)
	}
	repo := persistence.NewAuthRepository(tx)
	if event.Operation == "deactivated" {
		return repo.DeleteUserRole(context.Background(), persistence.UserRoleRecord{UserID: payload.UserID, Role: payload.Role})
	}
	return repo.UpsertUserRole(context.Background(), persistence.UserRoleRecord{UserID: payload.UserID, Role: payload.Role})
}
