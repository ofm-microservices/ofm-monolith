package main

import (
	"context"
	"log"
	auth_routes "ofm_backend/cmd/ofm_backend/api/auth/routes"
	chat_routes "ofm_backend/cmd/ofm_backend/api/chat/routes"
	websocketmanager "ofm_backend/cmd/ofm_backend/api/chat/websocket_manager"
	filter_params_routes "ofm_backend/cmd/ofm_backend/api/filter_params/routes"
	freelance_routes "ofm_backend/cmd/ofm_backend/api/freelance/routes"
	home_data_routes "ofm_backend/cmd/ofm_backend/api/home_data/routes"
	my_profile_routes "ofm_backend/cmd/ofm_backend/api/my_profile/routes"
	order_routes "ofm_backend/cmd/ofm_backend/api/order/routes"
	payment_routes "ofm_backend/cmd/ofm_backend/api/payment/routes"
	payment_service "ofm_backend/cmd/ofm_backend/api/payment/service"
	search_routes "ofm_backend/cmd/ofm_backend/api/search/routes"
	user_routes "ofm_backend/cmd/ofm_backend/api/user/routes"
	apiv2 "ofm_backend/cmd/ofm_backend/api/v2"
	"ofm_backend/cmd/ofm_backend/utils"
	"ofm_backend/cmd/ofm_backend/utils/rsa_encryption"
	"ofm_backend/internal/config"
	"ofm_backend/internal/database"
	"ofm_backend/internal/migration"
	"ofm_backend/internal/observability"
	"ofm_backend/internal/persistence"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/ofm-microservices/ofm-common/pkg/logging"
	sharedmetrics "github.com/ofm-microservices/ofm-common/pkg/observability/metrics"
)

func main() {
	utils.LoadEnvValues()
	stopCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	obs, err := observability.New(context.Background())
	if err != nil {
		log.Fatal("observability initialization err:", err)
	}
	defer func() { _ = obs.Shutdown(context.Background()) }()
	obs.Logger.Info("monolith starting")

	s3Client := config.InitS3Client()
	rsa_encryption.TryToLoadRSAKeys()
	posgresqlDb := database.ConnectToPostgresDB()
	if err := database.ApplyPostgresMigrations(context.Background(), posgresqlDb); err != nil {
		obs.Logger.Error("postgres migration failed", logging.Err(err))
		return
	}
	store := persistence.New(posgresqlDb)
	migrationTopics := envOrDefault("MIGRATION_KAFKA_TOPICS", migration.DefaultTopics())
	if err := migration.ValidateTopics(migrationTopics); err != nil {
		obs.Logger.Error("migration topic validation failed", logging.Err(err))
		return
	}
	migrationConsumer, migrationErr := migration.NewConsumer(
		store,
		envOrDefault("MIGRATION_KAFKA_BROKERS", "127.0.0.1:9092"),
		migrationTopics,
		envOrDefault("MIGRATION_KAFKA_CONSUMER_GROUP", "monolith-projection"),
	)
	if migrationErr != nil {
		obs.Logger.Error("migration consumer initialization failed", logging.Err(migrationErr))
		return
	}
	migrationConsumer.SetDLQTopic(envOrDefault("MIGRATION_KAFKA_DLQ_TOPIC", "migration.dead-letter"))
	migrationConsumer.SetMappingOnly(envOrDefault("MIGRATION_PROJECTION_MODE", "mapping-only") == "mapping-only")
	// Recovery commands leave PostgreSQL through the Debezium CDC connector.
	// The monolith no longer polls migration_fallback_outbox or publishes to
	// Kafka directly; the transaction only owns the business write and outbox
	// insert, while CDC observes the committed row.
	store.SetObservability(obs)
	migrationConsumer.SetObservability(obs)
	defer migrationConsumer.Close()
	go func() {
		if err := migrationConsumer.Subscribe(stopCtx); err != nil {
			obs.Logger.Error("migration consumer stopped", logging.Err(err))
		}
	}()
	defer func() {
		posgresqlDb.Close()
	}()

	app := fiber.New()
	app.Use(obs.HTTPMiddleware())
	app.Use(config.ConfigCors())
	app.Use(config.ConfigRateLimiter())
	app.Use(migration.FallbackCapture(store, envOrDefault("MIGRATION_RECOVERY_COMMAND_TOPIC", "migration.recovery.commands")))
	app.Get("/internal/observability/projection", func(c *fiber.Ctx) error {
		var result struct {
			Pending    int64 `json:"projection_pending"`
			Failures   int64 `json:"projection_failures"`
			Fallback   int64 `json:"fallback_outbox_active"`
			Duplicates int64 `json:"id_mapping_duplicates"`
		}
		if err := posgresqlDb.Get(&result.Pending, `SELECT count(*) FROM migration_pending_projections`); err != nil {
			return fiber.ErrServiceUnavailable
		}
		if err := posgresqlDb.Get(&result.Failures, `SELECT count(*) FROM migration_projection_failures`); err != nil {
			return fiber.ErrServiceUnavailable
		}
		if err := posgresqlDb.Get(&result.Fallback, `SELECT count(*) FROM migration_fallback_outbox WHERE status IN ('pending','retrying')`); err != nil {
			return fiber.ErrServiceUnavailable
		}
		if err := posgresqlDb.Get(&result.Duplicates, `SELECT count(*) - count(DISTINCT concat(entity_type, ':', uuid_id::text)) FROM migration_id_mapping`); err != nil {
			return fiber.ErrServiceUnavailable
		}
		return c.JSON(result)
	})

	apiGroup := app.Group("/api/v1")
	auth_routes.RegisterAuthRoutes(apiGroup, posgresqlDb, s3Client)
	freelance_routes.RegisterFreelanceRoutes(apiGroup, posgresqlDb)
	user_routes.RegisterUserRoutes(apiGroup, posgresqlDb)
	filter_params_routes.RegisterFilterParamsRoutes(apiGroup)
	search_routes.RegisterSearchRoutes(apiGroup)
	home_data_routes.RegisterHomeDataRoutes(apiGroup, posgresqlDb)
	paymentService := payment_service.NewPaymentService(posgresqlDb)
	payment_routes.RegisterPaymentRoutes(apiGroup, posgresqlDb, paymentService)
	order_routes.RegisterOrderRoutes(apiGroup, posgresqlDb, s3Client)
	my_profile_routes.RegisterMyProfileRoutes(apiGroup, posgresqlDb, s3Client)
	wsManager := websocketmanager.NewWebSocketManager()
	chat_routes.RegisterChatRoutes(apiGroup, posgresqlDb, wsManager)

	v2Handler := apiv2.NewHandlerWithStore(store, paymentService, wsManager, s3Client, obs.Logger)
	app.Use(v2Handler.NumericIDBoundary())
	apiv2.RegisterRoutes(app.Group("/api/v2"), v2Handler)
	if strings.EqualFold(strings.TrimSpace(os.Getenv("STRIPE_FAKE_ENABLED")), "true") {
		apiv2.RegisterFakeStripeRoutes(app.Group("/api/v2"), v2Handler)
	}

	metricsCtx, metricsCancel := context.WithCancel(stopCtx)
	defer metricsCancel()
	go func() {
		if err := sharedmetrics.StartServer(metricsCtx, sharedmetrics.Config{Enabled: envBool("METRICS_ENABLED", true), Host: envOrDefault("METRICS_HOST", "0.0.0.0"), Port: envInt("METRICS_PORT", 9600), Path: envOrDefault("METRICS_PATH", "/metrics")}, obs.Meter, obs.Logger); err != nil {
			obs.Logger.Error("metrics server stopped", logging.Err(err))
		}
	}()
	serverErr := make(chan error, 1)
	go func() { serverErr <- app.Listen(":" + envOrDefault("HTTP_PORT", "8000")) }()
	select {
	case err := <-serverErr:
		obs.Logger.Error("http server stopped", logging.Err(err))
	case <-stopCtx.Done():
		obs.Logger.Info("shutdown signal received")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = app.ShutdownWithContext(shutdownCtx)
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func envBool(key string, fallback bool) bool {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(value)
	return err == nil && parsed
}
