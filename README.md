# OFM Monolith

Legacy compatibility app and migration projection target; new business ownership belongs in microservices.

## Ownership and flow

Fiber HTTP/PostgreSQL; Stripe; RustFS S3; Kafka projection consumers and mapping tables.

## Technologies and libraries

Go, Fiber, pgx/sqlx, Stripe Go SDK, AWS S3 SDK, Kafka, zap, Prometheus, OTel.

| Library | Role |
|---|---|
| `pgx/v5` and `sqlx` | PostgreSQL driver and SQL convenience layer for the service-owned write model. |
| `stripe-go/v85` | Stripe API integration for payment operations. |
| `gofiber/fiber` | HTTP routing and middleware at this service’s HTTP boundary. |
| `segmentio/kafka-go` | Kafka consumer/producer integration for event, CDC, or recovery flows. |
| `go.uber.org/zap` / `ofm-common/pkg/logging` | Structured JSON application logs. |
| `prometheus/client_golang` / shared metrics | Counters, histograms and `/metrics` exposition. |
| OpenTelemetry SDK + OTLP | Distributed trace creation/export; HTTP/gRPC instrumentation where the service has those boundaries. |

## Environment variables

| Variable | Required / default | Purpose |
|---|---|---|
| `ACCESS_TOKEN_EXPIRATION` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `APP_ENV` | Optional; unset unless needed | Selects the runtime environment. |
| `AUTH_FIXED_VERIFICATION_CODE` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `AWS_BUCKET` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `AWS_REGION` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `DB_HOST` | Optional; unset unless needed | PostgreSQL hostname. |
| `DB_NAME` | Optional; unset unless needed | Database name. |
| `DB_PASSWORD` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `DB_PORT` | Optional; unset unless needed | PostgreSQL port. |
| `DB_SSL_MODE` | Optional; unset unless needed | Database connection or pool configuration. |
| `DB_USER` | Optional; unset unless needed | Database username. |
| `EMAIL_PASSWORD` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `ENCRYPTION_KEY` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `FILE_SERVER_HOST` | Optional; unset unless needed | Listener or dependency hostname. |
| `FRONTEND_HOST` | Optional; unset unless needed | Listener or dependency hostname. |
| `JWT_SECRET` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `MAX_CONNECTIONS` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MAX_FREELANCE_BY_ID_REVIEWS` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MAX_MY_PROFILE_ORDER_RESULTS` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MAX_MY_PROFILE_REQUEST_RESULTS` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MAX_MY_PROFILE_SERVICE_RESULTS` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MAX_SEARCH_RESULTS` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MAX_USER_BY_ID_REVIEWS` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MAX_USER_BY_ID_SERVICES` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `MIGRATION_FALLBACK_SKIP_EXTERNAL_SIDE_EFFECTS` | Optional; unset unless needed | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_ID_MAPPING_ENABLED` | Optional; unset unless needed | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_LEGACY_AUTH_WRITES_DISABLED` | Optional; unset unless needed | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_LEGACY_GIG_WRITES_DISABLED` | Optional; unset unless needed | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_LEGACY_ONBOARDING_WRITES_DISABLED` | Optional; unset unless needed | Migration routing, recovery, audit, or relay configuration. |
| `MIGRATION_LEGACY_ORDER_WRITES_DISABLED` | Optional; unset unless needed | Migration routing, recovery, audit, or relay configuration. |
| `MONOLITH_RATE_LIMIT_BYPASS_TOKEN` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `REFRESH_TOKEN_EXPIRATION` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `RSA_PRIVATE_KEY_PATH` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `RSA_PUBLIC_KEY_PATH` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `RUSTFS_ACCESS_KEY` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `RUSTFS_ENDPOINT` | Optional; unset unless needed | S3-compatible RustFS endpoint, bucket, or credential configuration. |
| `RUSTFS_REGION` | Optional; unset unless needed | S3-compatible RustFS endpoint, bucket, or credential configuration. |
| `RUSTFS_SECRET_KEY` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `SENDER_EMAIL` | Optional; unset unless needed | Outbound sender email address. |
| `SERVICE_FEE` | Optional; unset unless needed | Service-specific setting; see the owning config package for behavior. |
| `STRIPE_CONNECT_COUNTRY` | Optional; unset unless needed | Stripe API, webhook, or Connect configuration. |
| `STRIPE_CONNECT_REFRESH_URL` | Optional; unset unless needed | Stripe API, webhook, or Connect configuration. |
| `STRIPE_CONNECT_RETURN_URL` | Optional; unset unless needed | Stripe API, webhook, or Connect configuration. |
| `STRIPE_FAKE_ENABLED` | Optional; unset unless needed | Stripe API, webhook, or Connect configuration. |
| `STRIPE_FREELANCER_ONBOARDING_WEBHOOK_SECRET` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `STRIPE_PAYMENT_WEBHOOK_SECRET` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `STRIPE_SECRET_KEY` | Optional; unset unless needed | Secret or credential. Supply through a local secret or deployment secret; do not commit real values. |
| `TRACING_SAMPLE_RATIO` | Optional; unset unless needed | Fraction of traces sampled. |

The table follows the runtime configuration in `config/` (or `internal/config/`). See [`.env.example`](.env.example) for a local template. Never commit real credentials.

## Observability

Services use Uber `zap` structured JSON logs, Prometheus metrics and OpenTelemetry traces. Logs flow through Vector to ClickHouse/Grafana; Prometheus scrapes metrics; OTLP traces flow through the Collector to Tempo/Grafana. See observability configuration in [ofm-infra](https://github.com/ofm-microservices/ofm-infra).

## Tests

`go test ./...` includes standard Go tests, Testify assertions, SQL mocks, and Testcontainers integration tests. Live migration/parity tests are gated by dedicated `MIGRATION_LIVE_*` and `GATEWAY_V2_*` settings.

## Development

```sh
go test ./...
```

Runtime dependencies and deployment are orchestrated by ofm-infra. Keep legacy behavior limited to compatibility and migration needs.

## Related references

- Shared contracts: [ofm-common](https://github.com/ofm-microservices/ofm-common)
- Local infrastructure: [ofm-infra](https://github.com/ofm-microservices/ofm-infra)
