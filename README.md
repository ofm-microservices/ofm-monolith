# OFM Monolith

## Purpose

The monolith is the legacy application and migration target for the OFM microservice architecture. It remains responsible for the legacy API and receives migration projections; new business ownership belongs in the microservices. Status: migration context.

## Boundaries and flow

Legacy HTTP operations use the monolith application and PostgreSQL. Migration consumers receive Kafka events from Debezium and the migration bridge, then write projections, ID mappings, and processed-event identities in a target transaction before acknowledging Kafka.

The monolith must not publish duplicate business events for microservice-owned writes. Its projection tables are derived from service-owned data and are not the source of truth for migrated contexts.

## Local development and operations

Use the Dockerfile and orchestration commands in ofm-infra. Database, JWT, object storage, Kafka projection, and observability configuration must be provided through local environment settings; do not commit credentials.

Run the monolith tests from this repository and verify projection behavior through the full-system experiment when changing migration consumers. Diagnose API traces, PostgreSQL transactions, Kafka consumer lag, migration bridge logs, projection failures, ID mappings, and processed-event records.

## Limitations

The monolith is compatibility and migration infrastructure, not the preferred place for new bounded-context business logic.

